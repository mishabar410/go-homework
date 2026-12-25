package handler

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"

	"example.com/order-service/internal/order"
	"github.com/go-chi/chi/v5"
	httpSwagger "github.com/swaggo/http-swagger/v2"
)

type OrderService interface {
	Create(context.Context, order.CreateOrderInput) (order.Order, error)
	GetByID(context.Context, int64) (order.Order, error)
	List(context.Context) ([]order.Order, error)
	UpdateStatus(context.Context, int64, order.Status) (order.Order, error)
	History(context.Context, int64) ([]order.StatusChange, error)
}

type Handler struct {
	service OrderService
	logger  *slog.Logger
}

func NewRouter(service OrderService, logger *slog.Logger) http.Handler {
	h := &Handler{service: service, logger: logger}
	router := chi.NewRouter()
	router.Use(requestLoggingMiddleware(logger), recoveryMiddleware(logger))
	router.NotFound(func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, 404, "route not found", "NOT_FOUND")
	})
	router.MethodNotAllowed(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.RawPath
		if path == "" {
			path = r.URL.Path
		}
		for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodPatch} {
			if router.Match(chi.NewRouteContext(), method, path) {
				w.Header().Add("Allow", method)
			}
		}
		writeError(w, http.StatusMethodNotAllowed, "method not allowed", "METHOD_NOT_ALLOWED")
	})
	router.Get("/health", h.health)
	router.Get("/api/v1/orders", h.list)
	router.Post("/api/v1/orders", h.create)
	router.Get("/api/v1/orders/{id}", h.get)
	router.Patch("/api/v1/orders/{id}/status", h.update)
	router.Get("/api/v1/orders/{id}/history", h.history)
	router.Get("/swagger/*", httpSwagger.Handler(httpSwagger.URL("doc.json")))
	return router
}

// @Summary Service health
// @Produce json
// @Success 200 {object} map[string]string
// @Failure 500 {object} errorResponse
// @Router /health [get]
func (h *Handler) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// @Summary Create an order
// @Produce json
// @Accept json
// @Param input body order.CreateOrderInput true "Request body"
// @Success 201 {object} order.Order
// @Failure 400 {object} errorResponse
// @Failure 500 {object} errorResponse
// @Router /api/v1/orders [post]
func (h *Handler) create(w http.ResponseWriter, r *http.Request) {
	var input order.CreateOrderInput
	if !decode(w, r, &input) {
		return
	}
	value, err := h.service.Create(r.Context(), input)
	h.respond(w, r, http.StatusCreated, value, err)
}

// @Summary List orders
// @Produce json
// @Success 200 {array} order.Order
// @Failure 500 {object} errorResponse
// @Router /api/v1/orders [get]
func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	values, err := h.service.List(r.Context())
	h.respond(w, r, http.StatusOK, values, err)
}

// @Summary Get an order
// @Produce json
// @Param id path int true "Positive order ID" minimum(1)
// @Success 200 {object} order.Order
// @Failure 400 {object} errorResponse
// @Failure 404 {object} errorResponse
// @Failure 500 {object} errorResponse
// @Router /api/v1/orders/{id} [get]
func (h *Handler) get(w http.ResponseWriter, r *http.Request) {
	id, ok := readID(w, r)
	if !ok {
		return
	}
	value, err := h.service.GetByID(r.Context(), id)
	h.respond(w, r, http.StatusOK, value, err)
}

// @Summary Update order status
// @Produce json
// @Param id path int true "Positive order ID" minimum(1)
// @Accept json
// @Param input body order.UpdateStatusInput true "Request body"
// @Success 200 {object} order.Order
// @Failure 400 {object} errorResponse
// @Failure 404 {object} errorResponse
// @Failure 409 {object} errorResponse
// @Failure 500 {object} errorResponse
// @Router /api/v1/orders/{id}/status [patch]
func (h *Handler) update(w http.ResponseWriter, r *http.Request) {
	id, ok := readID(w, r)
	if !ok {
		return
	}
	var input order.UpdateStatusInput
	if !decode(w, r, &input) {
		return
	}
	value, err := h.service.UpdateStatus(r.Context(), id, input.Status)
	h.respond(w, r, http.StatusOK, value, err)
}

// @Summary Get status history
// @Produce json
// @Param id path int true "Positive order ID" minimum(1)
// @Success 200 {array} order.StatusChange
// @Failure 400 {object} errorResponse
// @Failure 404 {object} errorResponse
// @Failure 500 {object} errorResponse
// @Router /api/v1/orders/{id}/history [get]
func (h *Handler) history(w http.ResponseWriter, r *http.Request) {
	id, ok := readID(w, r)
	if !ok {
		return
	}
	values, err := h.service.History(r.Context(), id)
	h.respond(w, r, http.StatusOK, values, err)
}

func readID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, 400, "id must be a positive integer", "INVALID_ID")
		return 0, false
	}
	return id, true
}

func decode[T any](w http.ResponseWriter, r *http.Request, target *T) bool {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	decoder.DisallowUnknownFields()
	var value *T
	if err := decoder.Decode(&value); err != nil || value == nil || decoder.Decode(new(json.RawMessage)) != io.EOF {
		writeError(w, 400, "invalid JSON request body", "INVALID_JSON")
		return false
	}
	*target = *value
	return true
}

func (h *Handler) respond(w http.ResponseWriter, r *http.Request, status int, value any, err error) {
	switch {
	case err == nil:
		writeJSON(w, status, value)
	case errors.Is(err, order.ErrInvalidOrder):
		writeError(w, 400, "invalid order items or total price", "INVALID_ORDER")
	case errors.Is(err, order.ErrInvalidStatus):
		writeError(w, 400, "unknown order status", "INVALID_STATUS")
	case errors.Is(err, order.ErrOrderNotFound):
		writeError(w, 404, "order not found", "ORDER_NOT_FOUND")
	case errors.Is(err, order.ErrInvalidStatusTransition):
		writeError(w, 409, "status transition is not allowed", "INVALID_STATUS_TRANSITION")
	default:
		h.logger.ErrorContext(r.Context(), "service error", "request_id", requestID(r), "error", err)
		writeError(w, 500, "internal server error", "INTERNAL_ERROR")
	}
}

type errorResponse struct {
	Error string `json:"error"`
	Code  string `json:"code"`
}

func writeError(w http.ResponseWriter, status int, message, code string) {
	writeJSON(w, status, errorResponse{Error: message, Code: code})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
