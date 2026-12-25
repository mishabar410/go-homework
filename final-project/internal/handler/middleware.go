package handler

import (
	"context"
	"log/slog"
	"net/http"
	"runtime/debug"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5/middleware"
)

type requestIDKey struct{}

func requestID(r *http.Request) string {
	id, _ := r.Context().Value(requestIDKey{}).(string)
	return id
}

func requestLoggingMiddleware(logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			id := strconv.FormatUint(middleware.NextRequestID(), 10)
			ctx := context.WithValue(r.Context(), requestIDKey{}, id)
			w.Header().Set("X-Request-ID", id)
			writer := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
			defer func() {
				status := writer.Status()
				if status == 0 {
					status = http.StatusOK
				}
				logger.InfoContext(ctx, "http request", "method", r.Method, "path", r.URL.Path,
					"status", status, "duration", time.Since(start).Milliseconds(), "request_id", id)
			}()
			next.ServeHTTP(writer, r.WithContext(ctx))
		})
	}
}

func recoveryMiddleware(logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer func() {
				if value := recover(); value != nil {
					logger.ErrorContext(r.Context(), "handler panic", "request_id", requestID(r),
						"panic", value, "stack", string(debug.Stack()))
					if writer, ok := w.(middleware.WrapResponseWriter); ok && writer.Status() != 0 {
						panic(http.ErrAbortHandler)
					}
					writeError(w, 500, "internal server error", "INTERNAL_ERROR")
				}
			}()
			next.ServeHTTP(w, r)
		})
	}
}
