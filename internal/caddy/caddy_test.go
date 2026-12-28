package caddy

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestBuildDeterministicAndShaped(t *testing.T) {
	routes := []Route{
		{Host: "b.example.com", Upstream: "127.0.0.1:32001"},
		{Host: "a.example.com", Upstream: "127.0.0.1:8080"},
	}
	c1, err := Build(routes, Options{Listen: ":443", ACMEEmail: "ops@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	c2, _ := Build([]Route{routes[1], routes[0]}, Options{Listen: ":443", ACMEEmail: "ops@example.com"})
	if string(c1) != string(c2) {
		t.Fatal("config depends on route order")
	}
	var cfg struct {
		Apps struct {
			HTTP struct {
				Servers map[string]struct {
					Listen []string `json:"listen"`
					Routes []struct {
						Match  []struct{ Host []string } `json:"match"`
						Handle []struct {
							Handler   string                  `json:"handler"`
							Upstreams []struct{ Dial string } `json:"upstreams"`
						} `json:"handle"`
					} `json:"routes"`
				} `json:"servers"`
			} `json:"http"`
			TLS json.RawMessage `json:"tls"`
		} `json:"apps"`
	}
	if err := json.Unmarshal(c1, &cfg); err != nil {
		t.Fatal(err)
	}
	srv := cfg.Apps.HTTP.Servers["dty"]
	if len(srv.Routes) != 2 || srv.Routes[0].Match[0].Host[0] != "a.example.com" ||
		srv.Routes[0].Handle[0].Upstreams[0].Dial != "127.0.0.1:8080" || srv.Listen[0] != ":443" {
		t.Fatalf("unexpected config: %s", c1)
	}
	if strings.Contains(string(cfg.Apps.TLS), "zerossl") {
		t.Fatalf("zerossl issuer with an email is rejected by Caddy: %s", cfg.Apps.TLS)
	}
	if !strings.Contains(string(cfg.Apps.TLS), "ops@example.com") {
		t.Fatal("ACME email missing")
	}
	if c3, _ := Build(nil, Options{}); strings.Contains(string(c3), "tls") {
		t.Fatal("tls block without email")
	}
}

func TestClientLoadSkipsUnchanged(t *testing.T) {
	var loads int
	var gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/load" || r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/json" {
			http.Error(w, "bad", 400)
			return
		}
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		loads++
	}))
	defer srv.Close()
	c := NewClient(srv.URL + "/")
	ctx := context.Background()
	for range 3 {
		if err := c.Load(ctx, []byte(`{"a":1}`), false); err != nil {
			t.Fatal(err)
		}
	}
	if loads != 1 || gotBody != `{"a":1}` {
		t.Fatalf("loads=%d body=%q", loads, gotBody)
	}
	c.Load(ctx, []byte(`{"a":1}`), true)
	c.Load(ctx, []byte(`{"a":2}`), false)
	if loads != 3 {
		t.Fatalf("loads=%d", loads)
	}
}

func TestClientLoadError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"error":"bad host"}`, 400)
	}))
	defer srv.Close()
	c := NewClient(srv.URL)
	err := c.Load(context.Background(), []byte(`{}`), false)
	if err == nil || !strings.Contains(err.Error(), "bad host") {
		t.Fatalf("err = %v", err)
	}
	// A failed load must not be cached as "last".
	srv.Config.Handler = http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
	if err := c.Load(context.Background(), []byte(`{}`), false); err != nil {
		t.Fatal(err)
	}
}

func TestEquivalent(t *testing.T) {
	if !Equivalent([]byte(`{"a":1,"b":[1]}`), []byte(`{"b":[1], "a":1}`)) {
		t.Fatal("expected equal")
	}
	if Equivalent([]byte(`{"a":1}`), []byte(`{"a":2}`)) || Equivalent([]byte(`x`), []byte(`x`)) {
		t.Fatal("expected not equal")
	}
}
