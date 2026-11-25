package main

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

func call(t *testing.T, handler http.Handler, method, path, body string, status int) *httptest.ResponseRecorder {
	t.Helper()
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(method, path, strings.NewReader(body)))
	if response.Code != status {
		t.Fatalf("%s %s: status %d, want %d, body %s", method, path, response.Code, status, response.Body)
	}
	return response
}

func TestUsers(t *testing.T) {
	var logs bytes.Buffer
	handler := routes(slog.New(slog.NewJSONHandler(&logs, nil)))

	if got := call(t, handler, "GET", "/healthz", "", 200).Body.String(); got != "ok" {
		t.Fatalf("health body = %q", got)
	}
	if got := call(t, handler, "GET", "/users", "", 200).Body.String(); strings.TrimSpace(got) != "[]" {
		t.Fatalf("empty user list = %q", got)
	}

	for _, input := range []string{
		`{"name":" ","age":30}`,
		`{"name":"Alice"}`,
		`{"name":"Alice","age":-1}`,
		`{"name":"Alice","age":30}{}`,
	} {
		call(t, handler, "POST", "/users", input, 400)
	}

	response := call(t, handler, "POST", "/users", `{"name":"Alice","age":30}`, 200)
	var created struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	pattern := regexp.MustCompile(`^[a-f0-9]{8}-[a-f0-9]{4}-7[a-f0-9]{3}-[89ab][a-f0-9]{3}-[a-f0-9]{12}$`)
	if !pattern.MatchString(created.ID) {
		t.Fatalf("invalid UUID v7: %q", created.ID)
	}

	response = call(t, handler, "GET", "/users", "", 200)
	var users []user
	if err := json.Unmarshal(response.Body.Bytes(), &users); err != nil {
		t.Fatal(err)
	}
	if want := (user{ID: created.ID, Name: "Alice", Age: 30}); len(users) != 1 || users[0] != want {
		t.Fatalf("users = %+v, want [%+v]", users, want)
	}

	path := "/users/" + created.ID
	call(t, handler, "GET", path, "", 200)
	call(t, handler, "PUT", path, `{"name":"Alice"}`, 400)
	call(t, handler, "PUT", path, `{"name":"Bob","age":0}`, 200)
	response = call(t, handler, "GET", path, "", 200)
	var updated user
	if err := json.Unmarshal(response.Body.Bytes(), &updated); err != nil {
		t.Fatal(err)
	}
	if want := (user{ID: created.ID, Name: "Bob", Age: 0}); updated != want {
		t.Fatalf("user = %+v, want %+v", updated, want)
	}
	call(t, handler, "DELETE", path, "", 204)
	call(t, handler, "GET", path, "", 404)
	call(t, handler, "PUT", path, `{"name":"Bob","age":0}`, 404)
	call(t, handler, "DELETE", path, "", 404)
}

func TestPanicIsLoggedWithRequestID(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	handler := requestID(logger, logRequests(recoverPanics(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic("test panic")
	}))))

	response := call(t, handler, "GET", "/test", "", 500)
	id := response.Header().Get("X-Request-ID")
	if id == "" {
		t.Fatal("missing request id")
	}

	decoder := json.NewDecoder(&logs)
	for _, message := range []string{"handler panic", "http request"} {
		var entry map[string]any
		if err := decoder.Decode(&entry); err != nil {
			t.Fatal(err)
		}
		if entry["msg"] != message || entry["request_id"] != id {
			t.Fatalf("unexpected log: %v", entry)
		}
		if message == "http request" {
			_, hasDuration := entry["duration_ms"].(float64)
			if entry["status"] != float64(500) || entry["method"] != "GET" || entry["path"] != "/test" || !hasDuration {
				t.Fatalf("unexpected request log: %v", entry)
			}
		}
	}
}
