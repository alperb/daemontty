// Package health probes a new container before it receives traffic (ADR 0026).
package health

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"time"
)

const (
	STATUS_HEALTHY_MINIMUM = 200
	STATUS_HEALTHY_MAXIMUM = 399

	DURATION_PROBE_TIMEOUT  = 5 * time.Second
	SIZE_BODY_DRAIN_MAXIMUM = 4 << 10

	USER_AGENT = "dtyd-health"
)

type Target struct {
	Host string
	Port int
	// Empty means "accepting TCP connections" is enough.
	Path string
	// Sent as the Host header so apps that route by virtual host answer.
	Domain string
}

func (t Target) address() string { return net.JoinHostPort(t.Host, strconv.Itoa(t.Port)) }

type Prober interface {
	// Returns a short description of what passed, e.g. "GET /healthz -> 200".
	Probe(ctx context.Context, t Target) (string, error)
}

type HTTP struct {
	client *http.Client
}

func NewHTTP() *HTTP {
	return &HTTP{client: &http.Client{
		Timeout: DURATION_PROBE_TIMEOUT,
		// A redirect (e.g. to a login page) still proves the app is up; following
		// it could leave the container and probe something else entirely.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func (h *HTTP) Probe(ctx context.Context, t Target) (string, error) {
	if t.Path == "" {
		return h.probeTCP(ctx, t)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+t.address()+t.Path, nil)
	if err != nil {
		return "", err
	}
	if t.Domain != "" {
		req.Host = t.Domain
	}
	req.Header.Set("User-Agent", USER_AGENT)
	resp, err := h.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("GET %s: %w", t.Path, unwrapURLError(err))
	}
	io.Copy(io.Discard, io.LimitReader(resp.Body, SIZE_BODY_DRAIN_MAXIMUM))
	resp.Body.Close()
	if resp.StatusCode < STATUS_HEALTHY_MINIMUM || resp.StatusCode > STATUS_HEALTHY_MAXIMUM {
		return "", fmt.Errorf("GET %s returned %d", t.Path, resp.StatusCode)
	}
	return fmt.Sprintf("GET %s -> %d", t.Path, resp.StatusCode), nil
}

func (h *HTTP) probeTCP(ctx context.Context, t Target) (string, error) {
	d := net.Dialer{Timeout: DURATION_PROBE_TIMEOUT}
	conn, err := d.DialContext(ctx, "tcp", t.address())
	if err != nil {
		return "", fmt.Errorf("tcp connect: %w", err)
	}
	conn.Close()
	return "tcp connect", nil
}

func unwrapURLError(err error) error {
	var ue interface{ Unwrap() error }
	if errors.As(err, &ue) {
		if inner := ue.Unwrap(); inner != nil {
			return inner
		}
	}
	return err
}
