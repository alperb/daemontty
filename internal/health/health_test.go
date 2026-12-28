package health

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

func target(t *testing.T, srv *httptest.Server, path string) Target {
	t.Helper()
	host, port, err := net.SplitHostPort(strings.TrimPrefix(srv.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	p, _ := strconv.Atoi(port)
	return Target{Host: host, Port: p, Path: path, Domain: "app.example.com"}
}

func TestHTTPProbe(t *testing.T) {
	var gotHost, gotPath, gotUA string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHost, gotPath, gotUA = r.Host, r.URL.Path, r.UserAgent()
		switch r.URL.Path {
		case "/ok":
			w.WriteHeader(http.StatusOK)
		case "/redirect":
			http.Redirect(w, r, "/elsewhere", http.StatusFound)
		case "/elsewhere":
			t.Error("redirect was followed")
		default:
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	defer srv.Close()
	p, ctx := NewHTTP(), context.Background()

	desc, err := p.Probe(ctx, target(t, srv, "/ok"))
	if err != nil || desc != "GET /ok -> 200" {
		t.Fatalf("ok: %q %v", desc, err)
	}
	if gotHost != "app.example.com" || gotPath != "/ok" || gotUA != USER_AGENT {
		t.Fatalf("request: host=%q path=%q ua=%q", gotHost, gotPath, gotUA)
	}
	if desc, err := p.Probe(ctx, target(t, srv, "/redirect")); err != nil || desc != "GET /redirect -> 302" {
		t.Fatalf("redirect: %q %v", desc, err)
	}
	if _, err := p.Probe(ctx, target(t, srv, "/down")); err == nil || !strings.Contains(err.Error(), "returned 503") {
		t.Fatalf("503: %v", err)
	}
}

func TestTCPProbe(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	p, ctx := NewHTTP(), context.Background()
	if desc, err := p.Probe(ctx, Target{Host: "127.0.0.1", Port: port}); err != nil || desc != "tcp connect" {
		t.Fatalf("open port: %q %v", desc, err)
	}
	ln.Close()
	if _, err := p.Probe(ctx, Target{Host: "127.0.0.1", Port: port}); err == nil {
		t.Fatal("closed port reported healthy")
	}
}

func TestConnectionRefusedIsReadable(t *testing.T) {
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	_, err := NewHTTP().Probe(context.Background(), Target{Host: "127.0.0.1", Port: port, Path: "/healthz"})
	if err == nil || !strings.HasPrefix(err.Error(), "GET /healthz: ") || strings.Contains(err.Error(), "http://") {
		t.Fatalf("err = %v", err)
	}
}
