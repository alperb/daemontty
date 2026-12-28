// Package caddy owns Caddy's entire config (ADR 0010): every sync replaces it
// wholesale, so the running config is a pure function of the routing table.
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

const (
	NAME_SERVER             = "dty"
	DEFAULT_HOST_LISTEN     = ":443"
	PATH_ADMIN_LOAD         = "/load"
	PATH_ADMIN_CONFIG       = "/config/"
	DURATION_ADMIN_TIMEOUT  = 30 * time.Second
	SIZE_ERROR_BODY_MAXIMUM = 4 << 10
	SIZE_CONFIG_MAXIMUM     = 8 << 20
)

type Route struct {
	Host     string
	Upstream string
}

type Options struct {
	Listen    string
	ACMEEmail string
}

// Routes are sorted so identical tables produce identical bytes, which is
// what lets Client.Load skip no-op reloads.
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
		listen = DEFAULT_HOST_LISTEN
	}
	cfg := obj{
		"apps": obj{
			"http": obj{
				"servers": obj{
					NAME_SERVER: obj{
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
						// Caddy's zerossl issuer takes an API key, not an email, and
						// rejects the whole config if given one; Let's Encrypt only.
						{"module": "acme", "email": opt.ACMEEmail},
					},
				}},
			},
		}
	}
	return json.Marshal(cfg)
}

type Client struct {
	AdminURL string
	HTTP     *http.Client

	mu   sync.Mutex
	last []byte
}

func NewClient(adminURL string) *Client {
	return &Client{AdminURL: strings.TrimRight(adminURL, "/"), HTTP: &http.Client{Timeout: DURATION_ADMIN_TIMEOUT}}
}

// Without force, loading the config this client last loaded successfully is a no-op.
func (c *Client) Load(ctx context.Context, cfg []byte, force bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !force && bytes.Equal(cfg, c.last) {
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.AdminURL+PATH_ADMIN_LOAD, bytes.NewReader(cfg))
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
		body, _ := io.ReadAll(io.LimitReader(resp.Body, SIZE_ERROR_BODY_MAXIMUM))
		return fmt.Errorf("caddy rejected config (%s): %s", resp.Status, strings.TrimSpace(string(body)))
	}
	c.last = append(c.last[:0], cfg...)
	return nil
}

func (c *Client) Running(ctx context.Context) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.AdminURL+PATH_ADMIN_CONFIG, nil)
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
	return io.ReadAll(io.LimitReader(resp.Body, SIZE_CONFIG_MAXIMUM))
}

func Equivalent(a, b []byte) bool {
	var x, y any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return false
	}
	xa, _ := json.Marshal(x)
	ya, _ := json.Marshal(y)
	return bytes.Equal(xa, ya)
}
