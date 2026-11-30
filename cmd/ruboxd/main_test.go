package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

func discardLog() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func TestRunCommands(t *testing.T) {
	tests := []struct {
		name       string
		args       []string
		wantErr    string
		wantUsage  bool
		envOverlay map[string]string
	}{
		{name: "help prints usage", args: []string{"help"}, wantUsage: true},
		{name: "unknown command fails with usage", args: []string{"deploy"}, wantErr: `unknown command "deploy"`, wantUsage: true},
		{name: "planned command is not implemented yet", args: []string{"migrate"}, wantErr: "not implemented"},
		{name: "serve rejects invalid config", args: []string{"serve"}, wantErr: "RUBOXD_INVITE_TTL",
			envOverlay: map[string]string{"RUBOXD_INVITE_TTL": "x"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stderr bytes.Buffer
			getenv := func(k string) string { return tt.envOverlay[k] }
			err := run(context.Background(), tt.args, getenv, &stderr, discardLog())
			switch {
			case tt.wantErr == "" && err != nil:
				t.Fatalf("run: unexpected error %v", err)
			case tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)):
				t.Fatalf("run: error = %v, want it to contain %q", err, tt.wantErr)
			}
			if got := strings.Contains(stderr.String(), "uso: ruboxd"); got != tt.wantUsage {
				t.Errorf("usage printed = %v, want %v", got, tt.wantUsage)
			}
		})
	}
}

func TestServeStopsOnCancel(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	getenv := func(k string) string {
		if k == "RUBOXD_ADDR" {
			return addr
		}
		return ""
	}
	go func() { done <- run(ctx, nil, getenv, io.Discard, discardLog()) }()

	url := fmt.Sprintf("http://%s/healthz", addr)
	deadline := time.Now().Add(5 * time.Second)
	for {
		resp, err := http.Get(url)
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("GET /healthz = %d", resp.StatusCode)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("server never came up: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("run returned %v after cancel", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("server did not shut down")
	}
}
