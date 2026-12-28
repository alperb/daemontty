package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/alperb/daemontty/internal/caddy"
	"github.com/alperb/daemontty/internal/deploy"
	"github.com/alperb/daemontty/internal/health"
	"github.com/alperb/daemontty/internal/runtime"
	"github.com/alperb/daemontty/internal/secrets"
	"github.com/alperb/daemontty/internal/store"
)

type fakeRT struct {
	mu      sync.Mutex
	n       int
	pullErr error
	running map[string]bool
	exec    *echoExec
}

func (f *fakeRT) Pull(context.Context, string, *runtime.RegistryAuth, io.Writer) error {
	return f.pullErr
}

func (f *fakeRT) ListManaged(context.Context) ([]runtime.Container, error) { return nil, nil }

func (f *fakeRT) Exec(_ context.Context, id string, cmd []string, cols, rows uint) (runtime.ExecSession, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.exec = &echoExec{ch: make(chan []byte, 16), cmd: cmd, size: [2]uint{cols, rows}}
	return f.exec, nil
}

func (f *fakeRT) Logs(_ context.Context, id string, tail int, follow bool) (<-chan runtime.LogLine, error) {
	ch := make(chan runtime.LogLine, 2)
	ch <- runtime.LogLine{Stream: runtime.STREAM_STDOUT, Text: "listening on :80 (" + id + ")"}
	ch <- runtime.LogLine{Stream: runtime.STREAM_STDERR, Text: "warning: tail=" + fmt.Sprint(tail)}
	close(ch)
	return ch, nil
}

func (f *fakeRT) RemoveImage(context.Context, string) error { return nil }

func (f *fakeRT) ImageID(_ context.Context, image string) (string, error) {
	return "sha256:" + image, nil
}

func (f *fakeRT) Run(context.Context, runtime.RunSpec) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.n++
	id := fmt.Sprintf("c%d", f.n)
	f.running[id] = true
	return id, nil
}

func (f *fakeRT) Inspect(_ context.Context, id string) (runtime.Container, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.running[id] {
		return runtime.Container{}, runtime.ErrNotFound
	}
	return runtime.Container{ID: id, Running: true, HostPort: 40000}, nil
}

func (f *fakeRT) Remove(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.running, id)
	return nil
}

func (f *fakeRT) Restart(context.Context, string) error { return nil }

type healthyProber struct{}

func (healthyProber) Probe(context.Context, health.Target) (string, error) { return "ok", nil }

type nopProxy struct{}

func (nopProxy) Load(context.Context, []byte, bool) error { return nil }
func (nopProxy) Running(context.Context) ([]byte, error)  { return nil, nil }

const (
	adminDomain = "deploy.example.com"
	password    = "correct horse battery staple"
)

type harness struct {
	t      *testing.T
	app    *fiber.App
	st     *store.Store
	rt     *fakeRT
	cookie string
}

func newHarness(t *testing.T) *harness { return newHarnessWith(t, true) }

func newHarnessWith(t *testing.T, enableShell bool) *harness {
	t.Helper()
	box, _ := secrets.NewBox(bytes.Repeat([]byte{9}, 32))
	st, err := store.Open(filepath.Join(t.TempDir(), "api.db"), box)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	hash, _ := secrets.HashPassword(password)
	st.SetAdminPassword(context.Background(), hash)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	rt := &fakeRT{running: map[string]bool{}}
	d := &deploy.Deployer{
		Store: st, RT: rt, Proxy: nopProxy{}, Caddy: caddy.Options{}, Timeout: 10 * time.Second, Log: log,
		AdminDomain: adminDomain, AdminUpstream: "127.0.0.1:8080",
		Health: healthyProber{}, HealthTimeout: time.Second, HealthInterval: time.Millisecond,
	}
	s := &Server{Store: st, Deployer: d, AdminDomain: adminDomain, Log: log, WriteTimeout: time.Minute, EnableShell: enableShell}
	return &harness{t: t, app: s.App(), st: st, rt: rt}
}

type opt func(*http.Request)

func bearer(tok string) opt {
	return func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+tok) }
}
func origin(o string) opt    { return func(r *http.Request) { r.Header.Set("Origin", o) } }
func header(k, v string) opt { return func(r *http.Request) { r.Header.Set(k, v) } }

func (h *harness) do(method, path string, body any, opts ...opt) (int, map[string]any) {
	h.t.Helper()
	var rd io.Reader
	if body != nil {
		js, _ := json.Marshal(body)
		rd = bytes.NewReader(js)
	}
	req := httptest.NewRequest(method, path, rd)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if h.cookie != "" {
		req.Header.Set("Cookie", h.cookie)
	}
	for _, o := range opts {
		o(req)
	}
	resp, err := h.app.Test(req, fiber.TestConfig{Timeout: 10 * time.Second})
	if err != nil {
		h.t.Fatal(err)
	}
	defer resp.Body.Close()
	for _, c := range resp.Cookies() {
		if c.Name == NAME_COOKIE_SESSION {
			h.cookie = c.Name + "=" + c.Value
		}
	}
	out := map[string]any{}
	raw, _ := io.ReadAll(resp.Body)
	_ = json.Unmarshal(raw, &out)
	return resp.StatusCode, out
}

func (h *harness) login() {
	h.t.Helper()
	if code, out := h.do("POST", "/api/login", map[string]string{"password": password}); code != 204 {
		h.t.Fatalf("login: %d %v", code, out)
	}
}

func (h *harness) mkApp(name string) {
	h.t.Helper()
	code, out := h.do("POST", "/api/apps", map[string]any{"name": name, "domain": name + ".example.com", "port": 8080})
	if code != 201 {
		h.t.Fatalf("create app: %d %v", code, out)
	}
}

func (h *harness) mkToken(app string) string {
	h.t.Helper()
	code, out := h.do("POST", "/api/apps/"+app+"/tokens", map[string]string{"name": "ci"})
	if code != 201 {
		h.t.Fatalf("create token: %d %v", code, out)
	}
	return out["secret"].(string)
}

// asCI drops the admin cookie so requests carry only the bearer token.
func (h *harness) asCI(f func()) {
	saved := h.cookie
	h.cookie = ""
	defer func() { h.cookie = saved }()
	f()
}

func deployBody(img string) map[string]any { return map[string]any{"image": img} }

func TestDeployTokenScopedToOneApp(t *testing.T) {
	h := newHarness(t)
	h.login()
	h.mkApp("a")
	h.mkApp("b")
	tokA := h.mkToken("a")

	h.asCI(func() {
		if code, out := h.do("POST", "/api/apps/a/deploy", deployBody("nginx:1"), bearer(tokA)); code != 200 {
			t.Fatalf("own app: %d %v", code, out)
		}
		code, out := h.do("POST", "/api/apps/b/deploy", deployBody("nginx:1"), bearer(tokA))
		if code != 401 {
			t.Fatalf("token A deployed app B: %d %v", code, out)
		}
		code2, out2 := h.do("POST", "/api/apps/does-not-exist/deploy", deployBody("nginx:1"), bearer(tokA))
		if code2 != 401 || out2["error"] != out["error"] {
			t.Fatalf("missing app must look identical to a foreign app: %d %v vs %v", code2, out2, out)
		}
		if code, _ := h.do("GET", "/api/apps/b/deploys/1", nil, bearer(tokA)); code != 401 {
			t.Fatalf("token A read app B's deploy: %d", code)
		}
	})
}

func TestDeployTokenCannotDoAdminThings(t *testing.T) {
	h := newHarness(t)
	h.login()
	h.mkApp("a")
	tok := h.mkToken("a")
	h.asCI(func() {
		cases := []struct{ method, path string }{
			{"GET", "/api/apps"},
			{"GET", "/api/apps/a"},
			{"GET", "/api/apps/a/env"},
			{"PUT", "/api/apps/a/env"},
			{"POST", "/api/apps/a/tokens"},
			{"GET", "/api/apps/a/tokens"},
			{"DELETE", "/api/apps/a"},
			{"POST", "/api/apps/a/restart"},
			{"PUT", "/api/apps/a/registry"},
			{"POST", "/api/apps"},
		}
		for _, tc := range cases {
			if code, _ := h.do(tc.method, tc.path, map[string]any{}, bearer(tok)); code != 401 {
				t.Errorf("%s %s with deploy token: %d", tc.method, tc.path, code)
			}
		}
	})
}

func TestRevokedAndMalformedTokens(t *testing.T) {
	h := newHarness(t)
	h.login()
	h.mkApp("a")
	tok := h.mkToken("a")
	_, list := h.do("GET", "/api/apps/a/tokens", nil)
	id := list["tokens"].([]any)[0].(map[string]any)["id"].(float64)
	if code, _ := h.do("DELETE", fmt.Sprintf("/api/apps/a/tokens/%d", int(id)), nil); code != 204 {
		t.Fatalf("revoke: %d", code)
	}
	h.asCI(func() {
		for _, tk := range []string{tok, "garbage", "dty_" + strings.Repeat("A", 43), ""} {
			if code, _ := h.do("POST", "/api/apps/a/deploy", deployBody("nginx:1"), bearer(tk)); code != 401 {
				t.Errorf("token %q: %d", tk, code)
			}
		}
		if code, _ := h.do("POST", "/api/apps/a/deploy", deployBody("nginx:1"), header("Authorization", tok)); code != 401 {
			t.Errorf("non-Bearer scheme accepted: %d", code)
		}
	})
}

func TestTokenSecretShownOnce(t *testing.T) {
	h := newHarness(t)
	h.login()
	h.mkApp("a")
	secret := h.mkToken("a")
	if !strings.HasPrefix(secret, "dty_") {
		t.Fatalf("secret %q", secret)
	}
	_, list := h.do("GET", "/api/apps/a/tokens", nil)
	js, _ := json.Marshal(list)
	if strings.Contains(string(js), secret) || strings.Contains(string(js), secrets.HashToken(secret)) {
		t.Fatal("token list leaks the secret or its hash")
	}
}

func TestRollbackEndpoint(t *testing.T) {
	h := newHarness(t)
	h.login()
	h.mkApp("a")
	h.mkApp("b")
	tokA := h.mkToken("a")
	h.asCI(func() {
		if code, out := h.do("POST", "/api/apps/a/rollback", nil, bearer(tokA)); code != 409 || !strings.Contains(out["error"].(string), "nothing to roll back to") {
			t.Fatalf("no target: %d %v", code, out)
		}
		_, first := h.do("POST", "/api/apps/a/deploy", deployBody("nginx:1"), bearer(tokA))
		h.do("POST", "/api/apps/a/deploy", deployBody("nginx:2"), bearer(tokA))

		code, out := h.do("POST", "/api/apps/a/rollback", nil, bearer(tokA))
		dep := out["deploy"].(map[string]any)
		firstID := first["deploy"].(map[string]any)["id"]
		if code != 200 || dep["status"] != "succeeded" || dep["rollback_of"] != firstID || dep["image_id"] != "sha256:docker.io/library/nginx:1" {
			t.Fatalf("rollback: %d %v", code, out)
		}
		if code, _ := h.do("POST", "/api/apps/b/rollback", nil, bearer(tokA)); code != 401 {
			t.Fatalf("token A rolled back app B: %d", code)
		}
		if code, _ := h.do("POST", "/api/apps/a/rollback", map[string]any{"deploy_id": 999}, bearer(tokA)); code != 404 {
			t.Fatalf("unknown target: %d", code)
		}
		if code, _ := h.do("POST", "/api/apps/a/rollback", map[string]any{"deploy_id": dep["id"]}, bearer(tokA)); code != 409 {
			t.Fatalf("already live target: %d", code)
		}
		if code, out := h.do("POST", "/api/apps/a/rollback?wait=false", nil, bearer(tokA)); code != 202 || out["status_url"] == nil {
			t.Fatalf("async rollback: %d %v", code, out)
		}
	})
}

func TestDeployResults(t *testing.T) {
	h := newHarness(t)
	h.login()
	h.mkApp("a")
	tok := h.mkToken("a")
	h.asCI(func() {
		code, out := h.do("POST", "/api/apps/a/deploy", map[string]any{"image": "registry.gitlab.com/x/y:abc", "env": map[string]string{"K": "v"}}, bearer(tok))
		dep := out["deploy"].(map[string]any)
		if code != 200 || dep["status"] != "succeeded" || dep["trigger"] != "api" || !strings.Contains(dep["log"].(string), "succeeded") {
			t.Fatalf("deploy: %d %v", code, out)
		}
		h.rt.pullErr = errors.New("manifest unknown")
		code, out = h.do("POST", "/api/apps/a/deploy", deployBody("nginx:missing"), bearer(tok))
		if code != 422 || !strings.Contains(out["error"].(string), "manifest unknown") {
			t.Fatalf("failed deploy: %d %v", code, out)
		}
		h.rt.pullErr = nil
		code, out = h.do("POST", "/api/apps/a/deploy?wait=false", deployBody("nginx:2"), bearer(tok))
		if code != 202 || !strings.HasPrefix(out["status_url"].(string), "/api/apps/a/deploys/") {
			t.Fatalf("async deploy: %d %v", code, out)
		}
	})
}

func TestDeployInputValidation(t *testing.T) {
	h := newHarness(t)
	h.login()
	h.mkApp("a")
	tok := h.mkToken("a")
	h.asCI(func() {
		bad := []map[string]any{
			{"image": "nginx; rm -rf /"},
			{"image": ""},
			{"image": "nginx", "env": map[string]string{"BAD-KEY": "x"}},
			{"image": "nginx", "extra": true},
		}
		for _, b := range bad {
			if code, out := h.do("POST", "/api/apps/a/deploy", b, bearer(tok)); code != 400 {
				t.Errorf("%v: %d %v", b, code, out)
			}
		}
		if code, _ := h.do("POST", "/api/apps/a/deploy", deployBody("nginx"), bearer(tok), header("Content-Type", "text/plain")); code != 415 {
			t.Errorf("non-JSON body: %d", code)
		}
	})
	if h.rt.n != 0 {
		t.Fatal("a container was started for invalid input")
	}
}

func TestAdminSessionAndCSRF(t *testing.T) {
	h := newHarness(t)
	if code, _ := h.do("GET", "/api/apps", nil); code != 401 {
		t.Fatalf("unauthenticated: %d", code)
	}
	if code, _ := h.do("POST", "/api/login", map[string]string{"password": "wrong password!"}); code != 401 {
		t.Fatalf("wrong password: %d", code)
	}
	h.login()
	if code, _ := h.do("POST", "/api/apps", map[string]any{"name": "x", "domain": "x.example.com", "port": 80}, origin("https://evil.example")); code != 403 {
		t.Fatalf("cross-origin POST: %d", code)
	}
	if code, _ := h.do("POST", "/api/apps", map[string]any{"name": "x", "domain": "x.example.com", "port": 80}, origin("https://"+adminDomain)); code != 201 {
		t.Fatalf("same-origin POST: %d", code)
	}
	if code, out := h.do("POST", "/api/apps", map[string]any{"name": "y", "domain": adminDomain, "port": 80}); code != 400 {
		t.Fatalf("admin domain as app domain: %d %v", code, out)
	}
	if code, _ := h.do("POST", "/api/apps", map[string]any{"name": "z", "domain": "x.example.com", "port": 80}); code != 409 {
		t.Fatalf("duplicate domain: %d", code)
	}
	h.do("POST", "/api/logout", nil)
	if code, _ := h.do("GET", "/api/apps", nil); code != 401 {
		t.Fatalf("after logout: %d", code)
	}
}

func TestEnvRoundTripAndAppView(t *testing.T) {
	h := newHarness(t)
	h.login()
	h.mkApp("a")
	if code, out := h.do("PUT", "/api/apps/a/env", map[string]any{"env": map[string]string{"DB_URL": "postgres://x", "A": "1"}}); code != 200 {
		t.Fatalf("put env: %d %v", code, out)
	}
	_, out := h.do("GET", "/api/apps/a/env", nil)
	if env := out["env"].(map[string]any); env["DB_URL"] != "postgres://x" || env["A"] != "1" {
		t.Fatalf("env = %v", out)
	}
	_, out = h.do("GET", "/api/apps/a", nil)
	js, _ := json.Marshal(out)
	if strings.Contains(string(js), "postgres://x") {
		t.Fatal("app view leaks env values")
	}
	if code, _ := h.do("PUT", "/api/apps/a/env", map[string]any{"env": map[string]string{"1BAD": "x"}}); code != 400 {
		t.Fatalf("invalid env key: %d", code)
	}
}

func TestLoginRateLimit(t *testing.T) {
	h := newHarness(t)
	for range COUNT_LOGIN_FAILURES_PER_IP_MAXIMUM {
		h.do("POST", "/api/login", map[string]string{"password": "nope nope nope"})
	}
	if code, _ := h.do("POST", "/api/login", map[string]string{"password": password}); code != 429 {
		t.Fatalf("expected lockout even with the right password, got %d", code)
	}
}

func TestLoginLimiterWindow(t *testing.T) {
	now := time.Now()
	l := newLoginLimiter(func() time.Time { return now })
	for range COUNT_LOGIN_FAILURES_PER_IP_MAXIMUM {
		l.fail("1.2.3.4")
	}
	if l.allow("1.2.3.4") || !l.allow("5.6.7.8") {
		t.Fatal("per-IP limit wrong")
	}
	now = now.Add(DURATION_LOGIN_WINDOW)
	if !l.allow("1.2.3.4") {
		t.Fatal("window did not reset")
	}
}

func TestUnknownAPIRouteIsJSON404AndStaticServed(t *testing.T) {
	h := newHarness(t)
	if code, out := h.do("GET", "/api/nope", nil); code != 404 || out["error"] == nil {
		t.Fatalf("%d %v", code, out)
	}
	req := httptest.NewRequest("GET", "/", nil)
	resp, err := h.app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 || !strings.Contains(string(body), "dty") || resp.Header.Get("X-Frame-Options") != "DENY" {
		t.Fatalf("index: %d %s", resp.StatusCode, body)
	}
}
