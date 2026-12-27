// Package caddy renders DaemonTTY's routing table into a Caddy JSON config
// and applies it through Caddy's admin API. DaemonTTY owns the whole Caddy
// config (ADR 0010): every sync replaces it wholesale, so the result is a
// pure function of the database plus container state.
package caddy

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

// Route sends HTTPS traffic for Host to Upstream (host:port).
type Route struct {
	Host     string
	Upstream string
}

type Options struct {
	Listen    string // e.g. ":443"
	ACMEEmail string // optional
}

// Build renders a complete Caddy config. Routes are sorted so identical inputs
// produce identical bytes (which lets Client skip no-op reloads).
func Build(routes []Route, opt Options) ([]byte, error) {
	sorted := append([]Route(nil), routes...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Host < sorted[j].Host })

	type obj = map[string]any
	rs := make([]obj, 0, len(sorted))
	for _, r := range sorted {
		rs = append(rs, obj{
			"match": []obj{{"host": []string{r.Host}}},
			"handle": []obj{{
				"handler":   "reverse_proxy",
				"upstreams": []obj{{"dial": r.Upstream}},
			}},
			"terminal": true,
		})
	}
	listen := opt.Listen
	if listen == "" {
		listen = ":443"
	}
	cfg := obj{
		"apps": obj{
			"http": obj{
				"servers": obj{
					"dty": obj{
						"listen": []string{listen},
						"routes": rs,
					},
				},
			},
		},
	}
	if opt.ACMEEmail != "" {
		cfg["apps"].(obj)["tls"] = obj{
			"automation": obj{
				"policies": []obj{{
					"issuers": []obj{
						{"module": "acme", "email": opt.ACMEEmail},
						{"module": "zerossl", "email": opt.ACMEEmail},
					},
				}},
			},
		}
	}
	return json.Marshal(cfg)
}

// Client talks to Caddy's admin API.
type Client struct {
	AdminURL string
	HTTP     *http.Client

	mu   sync.Mutex
	last []byte
}

func NewClient(adminURL string) *Client {
	return &Client{AdminURL: strings.TrimRight(adminURL, "/"), HTTP: &http.Client{Timeout: 30 * time.Second}}
}

// Load replaces Caddy's running config with cfg. If cfg equals the last
// config successfully loaded by this client, it is a no-op unless force.
func (c *Client) Load(ctx context.Context, cfg []byte, force bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !force && bytes.Equal(cfg, c.last) {
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.AdminURL+"/load", bytes.NewReader(cfg))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("caddy admin API: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("caddy rejected config (%s): %s", resp.Status, strings.TrimSpace(string(body)))
	}
	c.last = append(c.last[:0], cfg...)
	return nil
}

// Running fetches Caddy's current config, used by the reconciler to detect
// that Caddy restarted with a different config (e.g. its default Caddyfile).
func (c *Client) Running(ctx context.Context) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.AdminURL+"/config/", nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("caddy admin API: %s", resp.Status)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 8<<20))
}

// Equivalent reports whether two JSON configs are semantically equal.
func Equivalent(a, b []byte) bool {
	var x, y any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return false
	}
	xa, _ := json.Marshal(x)
	ya, _ := json.Marshal(y)
	return bytes.Equal(xa, ya)
}
