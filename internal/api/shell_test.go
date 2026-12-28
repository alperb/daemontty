package api

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fasthttp/websocket"
	"github.com/gofiber/fiber/v3"
)

const EXIT_CODE_FAKE_SHELL = 7

// Echoes every write back as output; writing "exit\n" ends the session.
type echoExec struct {
	mu     sync.Mutex
	ch     chan []byte
	cmd    []string
	size   [2]uint
	closed bool
}

func (e *echoExec) Write(p []byte) (int, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return 0, io.ErrClosedPipe
	}
	if string(p) == "exit\n" {
		e.closed = true
		close(e.ch)
		return len(p), nil
	}
	e.ch <- append([]byte(nil), p...)
	return len(p), nil
}

func (e *echoExec) Read(p []byte) (int, error) {
	b, ok := <-e.ch
	if !ok {
		return 0, io.EOF
	}
	return copy(p, b), nil
}

func (e *echoExec) Resize(_ context.Context, cols, rows uint) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.size = [2]uint{cols, rows}
	return nil
}

func (e *echoExec) ExitCode(context.Context) (int, error) { return EXIT_CODE_FAKE_SHELL, nil }

func (e *echoExec) Close() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.closed {
		e.closed = true
		close(e.ch)
	}
	return nil
}

func (h *harness) listen() string {
	h.t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		h.t.Fatal(err)
	}
	go h.app.Listener(ln, fiber.ListenConfig{DisableStartupMessage: true})
	h.t.Cleanup(func() { h.app.Shutdown() })
	return ln.Addr().String()
}

func dialShell(addr, app, cookie, origin string, extra http.Header) (*websocket.Conn, int, error) {
	hdr := http.Header{}
	for k, v := range extra {
		hdr[k] = v
	}
	if cookie != "" {
		hdr.Set("Cookie", cookie)
	}
	if origin != "" {
		hdr.Set("Origin", origin)
	}
	conn, resp, err := websocket.DefaultDialer.Dial("ws://"+addr+"/api/apps/"+app+"/shell?shell=sh&cols=100&rows=30", hdr)
	status := 0
	if resp != nil {
		status = resp.StatusCode
	}
	return conn, status, err
}

func TestWebShellSession(t *testing.T) {
	h := newHarness(t)
	h.login()
	h.mkApp("a")
	tok := h.mkToken("a")
	h.asCI(func() { h.do("POST", "/api/apps/a/deploy", deployBody("nginx:1"), bearer(tok)) })
	addr := h.listen()
	origin := "https://" + adminDomain

	if _, status, err := dialShell(addr, "a", h.cookie, "https://evil.example", nil); err == nil || status != http.StatusForbidden {
		t.Fatalf("foreign origin: status %d, err %v", status, err)
	}
	if _, status, err := dialShell(addr, "a", "", origin, nil); err == nil || status != http.StatusUnauthorized {
		t.Fatalf("no session: status %d, err %v", status, err)
	}
	if _, status, err := dialShell(addr, "a", "", origin, http.Header{"Authorization": {"Bearer " + tok}}); err == nil || status != http.StatusUnauthorized {
		t.Fatalf("deploy token opened a shell: status %d, err %v", status, err)
	}

	conn, _, err := dialShell(addr, "a", h.cookie, origin, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	if err := conn.WriteMessage(websocket.BinaryMessage, []byte("hello\n")); err != nil {
		t.Fatal(err)
	}
	if kind, data, err := conn.ReadMessage(); err != nil || kind != websocket.BinaryMessage || string(data) != "hello\n" {
		t.Fatalf("echo: %d %q %v", kind, data, err)
	}
	conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"resize","cols":132,"rows":43}`))
	conn.WriteMessage(websocket.BinaryMessage, []byte("exit\n"))
	var exit struct {
		Type string `json:"type"`
		Code int    `json:"code"`
	}
	for {
		kind, data, err := conn.ReadMessage()
		if err != nil {
			t.Fatalf("no exit message: %v", err)
		}
		if kind == websocket.TextMessage && json.Unmarshal(data, &exit) == nil && exit.Type == MESSAGE_EXIT {
			break
		}
	}
	if exit.Code != EXIT_CODE_FAKE_SHELL {
		t.Fatalf("exit = %+v", exit)
	}
	h.rt.exec.mu.Lock()
	size, cmd := h.rt.exec.size, h.rt.exec.cmd
	h.rt.exec.mu.Unlock()
	if size != [2]uint{132, 43} || strings.Join(cmd, " ") != "/bin/sh" {
		t.Fatalf("resize/cmd: %v %v", size, cmd)
	}

	var events []map[string]any
	for range 50 {
		events = auditEvents(t, h, "?app=a")
		if len(events) > 0 && events[0]["action"] == ACTION_SHELL_CLOSE {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if events[0]["action"] != ACTION_SHELL_CLOSE || events[1]["action"] != ACTION_SHELL_OPEN {
		t.Fatalf("shell audit events: %v", actions(events))
	}
	closeDetail := events[0]["detail"].(map[string]any)
	if events[0]["actor_kind"] != ACTOR_ADMIN || closeDetail["exit_code"] != float64(EXIT_CODE_FAKE_SHELL) || closeDetail["shell"] != "sh" {
		t.Fatalf("shell.close event: %v", events[0])
	}
	js, _ := json.Marshal(events)
	if strings.Contains(string(js), "hello") {
		t.Fatal("keystrokes leaked into the audit log")
	}
}

func TestWebShellDisabledRemovesRoute(t *testing.T) {
	h := newHarnessWith(t, false)
	h.login()
	h.mkApp("a")
	if code, _, _ := h.stream("/api/apps/a/shell"); code != http.StatusNotFound {
		t.Fatalf("shell route exists while disabled: %d", code)
	}
}

func TestWebShellNeedsUpgradeAndDeploy(t *testing.T) {
	h := newHarness(t)
	h.login()
	h.mkApp("a")
	if code, _, _ := h.stream("/api/apps/a/shell"); code != http.StatusUpgradeRequired {
		t.Fatalf("plain GET: %d", code)
	}
	addr := h.listen()
	if _, status, err := dialShell(addr, "a", h.cookie, "https://"+adminDomain, nil); err == nil || status != http.StatusConflict {
		t.Fatalf("never deployed: %d %v", status, err)
	}
}
