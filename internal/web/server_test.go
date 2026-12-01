package web

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
)

const testSourceURL = "https://git.example.org/ruboxd"

func newTestServer(t *testing.T) *Server {
	t.Helper()
	s, err := NewServer(slog.New(slog.NewTextHandler(io.Discard, nil)), Options{SourceURL: testSourceURL})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestRoutes(t *testing.T) {
	tests := []struct {
		name       string
		method     string
		path       string
		wantStatus int
		wantBody   string
	}{
		{"health check answers ok", http.MethodGet, "/healthz", http.StatusOK, "ok\n"},
		{"health check rejects POST", http.MethodPost, "/healthz", http.StatusMethodNotAllowed, ""},
		{"unknown path is 404", http.MethodGet, "/nao-existe", http.StatusNotFound, ""},
		{"static files are served", http.MethodGet, "/static/app.css", http.StatusOK, ""},
	}
	srv := newTestServer(t)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			srv.ServeHTTP(rec, httptest.NewRequest(tt.method, tt.path, nil))
			if rec.Code != tt.wantStatus {
				t.Errorf("status = %d, want %d", rec.Code, tt.wantStatus)
			}
			if tt.wantBody != "" && rec.Body.String() != tt.wantBody {
				t.Errorf("body = %q, want %q", rec.Body.String(), tt.wantBody)
			}
		})
	}
}

func TestSecurityHeadersOnEveryResponse(t *testing.T) {
	want := map[string]string{
		"X-Frame-Options":        "DENY",
		"X-Content-Type-Options": "nosniff",
		"Referrer-Policy":        "same-origin",
	}
	srv := newTestServer(t)
	for _, path := range []string{"/healthz", "/nao-existe"} {
		t.Run(path, func(t *testing.T) {
			rec := httptest.NewRecorder()
			srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
			for k, v := range want {
				if got := rec.Header().Get(k); got != v {
					t.Errorf("%s = %q, want %q", k, got, v)
				}
			}
			if rec.Header().Get("Content-Security-Policy") == "" {
				t.Error("Content-Security-Policy is missing")
			}
		})
	}
}
