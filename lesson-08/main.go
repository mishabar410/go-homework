package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
)

type userInput struct {
	Name string `json:"name"`
	Age  *int   `json:"age"`
}

type user struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Age  int    `json:"age"`
}

type userStore struct {
	mu    sync.RWMutex
	users map[string]user
}

func (s *userStore) list() []user {
	s.mu.RLock()
	defer s.mu.RUnlock()

	users := make([]user, 0, len(s.users))
	for _, u := range s.users {
		users = append(users, u)
	}
	slices.SortFunc(users, func(a, b user) int {
		return strings.Compare(a.ID, b.ID)
	})
	return users
}

func (s *userStore) get(id string) (user, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	u, ok := s.users[id]
	return u, ok
}

func (s *userStore) create(u user) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.users[u.ID] = u
}

func (s *userStore) update(u user) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.users[u.ID]; !ok {
		return false
	}
	s.users[u.ID] = u
	return true
}

func (s *userStore) remove(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.users[id]; !ok {
		return false
	}
	delete(s.users, id)
	return true
}

func uuidV7() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	ms := time.Now().UnixMilli()
	for i := 5; i >= 0; i-- {
		b[i] = byte(ms)
		ms >>= 8
	}
	b[6] = b[6]&0x0f | 0x70
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:]), nil
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func readUser(w http.ResponseWriter, r *http.Request) (userInput, bool) {
	var input userInput
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	if err := decoder.Decode(&input); err != nil || decoder.Decode(new(any)) != io.EOF {
		writeError(w, http.StatusBadRequest, "ожидается один JSON-объект с полями name и age")
		return input, false
	}
	input.Name = strings.TrimSpace(input.Name)
	if input.Name == "" {
		writeError(w, http.StatusBadRequest, "name не должен быть пустым")
		return input, false
	}
	if input.Age == nil || *input.Age < 0 {
		writeError(w, http.StatusBadRequest, "age должен быть целым неотрицательным числом")
		return input, false
	}
	return input, true
}

func (s *userStore) handleCreate(w http.ResponseWriter, r *http.Request) {
	input, ok := readUser(w, r)
	if !ok {
		return
	}
	id, err := uuidV7()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "не удалось создать id")
		return
	}
	s.create(user{ID: id, Name: input.Name, Age: *input.Age})
	writeJSON(w, http.StatusOK, map[string]string{"id": id})
}

func (s *userStore) handleList(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.list())
}

func (s *userStore) handleGet(w http.ResponseWriter, r *http.Request) {
	u, ok := s.get(r.PathValue("user_id"))
	if !ok {
		writeError(w, http.StatusNotFound, "пользователь не найден")
		return
	}
	writeJSON(w, http.StatusOK, u)
}

func (s *userStore) handleUpdate(w http.ResponseWriter, r *http.Request) {
	input, ok := readUser(w, r)
	if !ok {
		return
	}
	u := user{ID: r.PathValue("user_id"), Name: input.Name, Age: *input.Age}
	if !s.update(u) {
		writeError(w, http.StatusNotFound, "пользователь не найден")
		return
	}
	writeJSON(w, http.StatusOK, u)
}

func (s *userStore) handleDelete(w http.ResponseWriter, r *http.Request) {
	if !s.remove(r.PathValue("user_id")) {
		writeError(w, http.StatusNotFound, "пользователь не найден")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type loggerKey struct{}

func requestID(logger *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, err := uuidV7()
		if err != nil {
			logger.Error("request id generation failed", "error", err)
			writeError(w, http.StatusInternalServerError, "не удалось создать request_id")
			return
		}
		w.Header().Set("X-Request-ID", id)
		ctx := context.WithValue(r.Context(), loggerKey{}, logger.With("request_id", id))
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func requestLogger(r *http.Request) *slog.Logger {
	logger, ok := r.Context().Value(loggerKey{}).(*slog.Logger)
	if !ok {
		return slog.Default()
	}
	return logger
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
		w.ResponseWriter.WriteHeader(status)
	}
}

func (w *statusWriter) Write(data []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(data)
}

func logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		writer := &statusWriter{ResponseWriter: w}
		defer func() {
			status := writer.status
			if status == 0 {
				status = http.StatusOK
			}
			requestLogger(r).InfoContext(r.Context(), "http request",
				"method", r.Method,
				"path", r.URL.Path,
				"status", status,
				"duration_ms", time.Since(started).Milliseconds(),
			)
		}()
		next.ServeHTTP(writer, r)
	})
}

func recoverPanics(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if value := recover(); value != nil {
				requestLogger(r).ErrorContext(r.Context(), "handler panic", "panic", value)
				if writer, ok := w.(*statusWriter); ok && writer.status != 0 {
					return
				}
				writeError(w, http.StatusInternalServerError, "внутренняя ошибка сервера")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func routes(logger *slog.Logger) http.Handler {
	store := &userStore{users: make(map[string]user)}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "ok")
	})
	mux.HandleFunc("POST /users", store.handleCreate)
	mux.HandleFunc("GET /users", store.handleList)
	mux.HandleFunc("GET /users/{user_id}", store.handleGet)
	mux.HandleFunc("PUT /users/{user_id}", store.handleUpdate)
	mux.HandleFunc("DELETE /users/{user_id}", store.handleDelete)
	return requestID(logger, logRequests(recoverPanics(mux)))
}

func main() {
	addr := os.Getenv("HTTP_ADDR")
	if addr == "" {
		addr = ":8080"
	}
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	server := &http.Server{
		Addr:              addr,
		Handler:           routes(logger),
		ReadHeaderTimeout: 5 * time.Second,
	}
	logger.Info("server is listening", "addr", addr)
	log.Fatal(server.ListenAndServe())
}
