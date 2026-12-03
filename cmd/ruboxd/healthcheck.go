package main

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"time"

	"github.com/shoui000/ruboxd/internal/config"
)

// healthTimeout bounds the whole check: Docker runs it every interval.
const healthTimeout = 3 * time.Second

// healthcheck asks the running server for /healthz. The image has no shell
// or curl (distroless), so Docker's HEALTHCHECK runs this command instead.
func healthcheck(ctx context.Context, getenv func(string) string) error {
	cfg, err := config.Load(getenv)
	if err != nil {
		return err
	}
	u, err := healthURL(cfg.Addr)
	if err != nil {
		return err
	}
	return checkHealth(ctx, u)
}

// healthURL is /healthz on the address the server listens on; a listen
// address without a host (":8080", "0.0.0.0:8080") is reached on loopback.
func healthURL(addr string) (string, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "", fmt.Errorf("healthcheck: RUBOXD_ADDR %q: %w", addr, err)
	}
	if ip := net.ParseIP(host); host == "" || (ip != nil && ip.IsUnspecified()) {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port) + "/healthz", nil
}

func checkHealth(ctx context.Context, url string) error {
	ctx, cancel := context.WithTimeout(ctx, healthTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return fmt.Errorf("healthcheck: %w", err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("healthcheck: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("healthcheck: %s answered %d", url, resp.StatusCode)
	}
	return nil
}
