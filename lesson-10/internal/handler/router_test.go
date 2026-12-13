package handler_test

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"example.com/order-service/internal/handler"
	"example.com/order-service/internal/order"
	"example.com/order-service/internal/repository/memory"
	"example.com/order-service/internal/service"
	"github.com/stretchr/testify/require"
)

func TestRequestErrors(t *testing.T) {
	router := handler.NewRouter(service.NewOrderService(memory.NewOrderRepository()), slog.New(slog.NewTextHandler(io.Discard, nil)))
	for _, tt := range []struct {
		name, method, path, body string
		status                   int
		wantJSON                 string
		allow                    []string
	}{
		{"null", http.MethodPost, "/api/v1/orders", "null", 400, `{"error":"invalid JSON request body","code":"INVALID_JSON"}`, nil},
		{"multiple JSON values", http.MethodPost, "/api/v1/orders", "{} {}", 400, `{"error":"invalid JSON request body","code":"INVALID_JSON"}`, nil},
		{"unknown field", http.MethodPost, "/api/v1/orders", `{"other":1}`, 400, `{"error":"invalid JSON request body","code":"INVALID_JSON"}`, nil},
		{"empty order", http.MethodPost, "/api/v1/orders", `{"items":[]}`, 400, `{"error":"invalid order items or total price","code":"INVALID_ORDER"}`, nil},
		{"unknown order", http.MethodGet, "/api/v1/orders/1", "", 404, `{"error":"order not found","code":"ORDER_NOT_FOUND"}`, nil},
		{"wrong method on collection", http.MethodPut, "/api/v1/orders", "", 405, `{"error":"method not allowed","code":"METHOD_NOT_ALLOWED"}`, []string{http.MethodGet, http.MethodPost}},
		{"wrong method on status", http.MethodGet, "/api/v1/orders/1/status", "", 405, `{"error":"method not allowed","code":"METHOD_NOT_ALLOWED"}`, []string{http.MethodPatch}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			response := httptest.NewRecorder()
			router.ServeHTTP(response, httptest.NewRequest(tt.method, tt.path, strings.NewReader(tt.body)))
			require.Equal(t, tt.status, response.Code)
			require.JSONEq(t, tt.wantJSON, response.Body.String())
			require.Equal(t, tt.allow, response.Header().Values("Allow"))
		})
	}
}

type panickingList struct {
	*service.OrderService
}

func (panickingList) List(context.Context) ([]order.Order, error) {
	panic("private failure")
}

func TestRecovery(t *testing.T) {
	var logs bytes.Buffer
	svc := service.NewOrderService(memory.NewOrderRepository())
	router := handler.NewRouter(panickingList{svc}, slog.New(slog.NewJSONHandler(&logs, nil)))
	response := httptest.NewRecorder()

	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/v1/orders", nil))

	require.Equal(t, http.StatusInternalServerError, response.Code)
	require.JSONEq(t, `{"error":"internal server error","code":"INTERNAL_ERROR"}`, response.Body.String())
	requestID := response.Header().Get("X-Request-ID")
	require.NotEmpty(t, requestID)
	require.Contains(t, logs.String(), "private failure")
	require.Contains(t, logs.String(), `"status":500`)
	require.Contains(t, logs.String(), `"request_id":"`+requestID+`"`)

	response = httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/health", nil))
	require.Equal(t, http.StatusOK, response.Code)
}
