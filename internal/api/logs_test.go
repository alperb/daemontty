package api

import (
	"io"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
)

func (h *harness) stream(path string, opts ...opt) (int, string, string) {
	h.t.Helper()
	req := httptest.NewRequest("GET", path, nil)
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
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header.Get("Content-Type"), string(body)
}

func jsonID(v any) string { return strconv.FormatInt(int64(v.(float64)), 10) }

func TestDeployLogStream(t *testing.T) {
	h := newHarness(t)
	h.login()
	h.mkApp("a")
	h.mkApp("b")
	tok := h.mkToken("a")
	h.asCI(func() {
		_, out := h.do("POST", "/api/apps/a/deploy", deployBody("nginx:1"), bearer(tok))
		depID := jsonID(out["deploy"].(map[string]any)["id"])
		code, ctype, body := h.stream("/api/apps/a/deploys/"+depID+"/log", bearer(tok))
		if code != 200 || ctype != MIME_EVENT_STREAM {
			t.Fatalf("stream: %d %q", code, ctype)
		}
		if !strings.Contains(body, "event: log\ndata: ") || !strings.Contains(body, "succeeded") {
			t.Fatalf("log events missing:\n%s", body)
		}
		if !strings.Contains(body, "event: done\ndata: {") || !strings.Contains(body, `"status":"succeeded"`) {
			t.Fatalf("done event missing:\n%s", body)
		}
		if strings.Count(body, "\ndata: ") != strings.Count(body, "event: ") {
			t.Fatalf("every event must carry exactly one data line:\n%s", body)
		}
		if code, _, _ := h.stream("/api/apps/b/deploys/"+depID+"/log", bearer(tok)); code != 401 {
			t.Fatalf("token A streamed app B's deploy log: %d", code)
		}
	})
	if code, _, _ := h.stream("/api/apps/a/deploys/999/log"); code != 404 {
		t.Fatalf("unknown deploy: %d", code)
	}
}

func TestAppLogStream(t *testing.T) {
	h := newHarness(t)
	h.login()
	h.mkApp("a")
	if code, _, _ := h.stream("/api/apps/a/logs"); code != 409 {
		t.Fatalf("never deployed: %d", code)
	}
	tok := h.mkToken("a")
	h.asCI(func() {
		h.do("POST", "/api/apps/a/deploy", deployBody("nginx:1"), bearer(tok))
		if code, _, _ := h.stream("/api/apps/a/logs", bearer(tok)); code != 401 {
			t.Fatalf("deploy token read app logs: %d", code)
		}
	})
	code, ctype, body := h.stream("/api/apps/a/logs?tail=50&follow=false")
	if code != 200 || ctype != MIME_EVENT_STREAM {
		t.Fatalf("app logs: %d %q", code, ctype)
	}
	if !strings.Contains(body, "event: stdout\ndata: listening on :80") || !strings.Contains(body, "event: stderr\ndata: warning: tail=50") {
		t.Fatalf("app log events:\n%s", body)
	}
}
