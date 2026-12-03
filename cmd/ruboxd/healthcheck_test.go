package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHealthURL(t *testing.T) {
	for addr, want := range map[string]string{
		":8080":          "http://127.0.0.1:8080/healthz",
		"0.0.0.0:9000":   "http://127.0.0.1:9000/healthz",
		"[::]:8080":      "http://127.0.0.1:8080/healthz",
		"127.0.0.1:8737": "http://127.0.0.1:8737/healthz",
		"[::1]:8080":     "http://[::1]:8080/healthz",
	} {
		got, err := healthURL(addr)
		if err != nil || got != want {
			t.Errorf("healthURL(%q) = %q, %v; want %q", addr, got, err, want)
		}
	}
	if _, err := healthURL("8080"); err == nil {
		t.Error("an address without a port was accepted")
	}
}

func TestCheckHealth(t *testing.T) {
	ok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/healthz" {
			http.NotFound(w, r)
		}
	}))
	defer ok.Close()
	if err := checkHealth(context.Background(), ok.URL+"/healthz"); err != nil {
		t.Errorf("healthy server: %v", err)
	}
	if err := checkHealth(context.Background(), ok.URL+"/outra"); err == nil || !strings.Contains(err.Error(), "404") {
		t.Errorf("404 = %v, want an error", err)
	}
	down := httptest.NewServer(http.NotFoundHandler())
	url := down.URL
	down.Close()
	if err := checkHealth(context.Background(), url+"/healthz"); err == nil {
		t.Error("a server that is down passed")
	}
}

func TestRunHealthcheck(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()
	addr := strings.TrimPrefix(srv.URL, "http://")
	env := map[string]string{"RUBOXD_ADDR": addr, "RUBOXD_DATA_DIR": t.TempDir()}
	if err := run(context.Background(), []string{"healthcheck"}, func(k string) string { return env[k] }, nil, nil, nil); err != nil {
		t.Errorf("run healthcheck: %v", err)
	}
}
