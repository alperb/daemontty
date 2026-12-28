package api

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"github.com/alperb/daemontty/internal/runtime"
	"github.com/alperb/daemontty/internal/store"
	"github.com/gofiber/contrib/v3/websocket"
	"github.com/gofiber/fiber/v3"
)

const (
	QUERY_SHELL = "shell"
	QUERY_COLS  = "cols"
	QUERY_ROWS  = "rows"

	DEFAULT_SHELL = "sh"

	DEFAULT_TERMINAL_COLS = 80
	DEFAULT_TERMINAL_ROWS = 24
	MAXIMUM_TERMINAL_COLS = 1000
	MAXIMUM_TERMINAL_ROWS = 500

	DURATION_SHELL_IDLE    = 30 * time.Minute
	DURATION_SHELL_CLEANUP = 10 * time.Second
	SIZE_SHELL_READ_BUFFER = 32 << 10

	ACTION_SHELL_OPEN  = "shell.open"
	ACTION_SHELL_CLOSE = "shell.close"

	MESSAGE_RESIZE = "resize"
	MESSAGE_EXIT   = "exit"
	MESSAGE_ERROR  = "error"

	KEY_LOCAL_SHELL = "shell"

	LENGTH_CONTAINER_ID_SHORT = 12
)

var shellCommands = map[string][]string{
	"sh":   {"/bin/sh"},
	"bash": {"/bin/bash"},
}

type shellRequest struct {
	app         store.App
	containerID string
	shell       string
	cols, rows  uint
	audit       store.AuditEvent
}

func terminalSize(raw string, def, maximum int) uint {
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return uint(def)
	}
	return uint(min(n, maximum))
}

// Runs before the WebSocket upgrade, while the HTTP request (session, client
// IP, query) is still available; the shell handler only sees the socket.
func (s *Server) prepareShell(c fiber.Ctx) error {
	if !websocket.IsWebSocketUpgrade(c) {
		return fiber.NewError(fiber.StatusUpgradeRequired, "the web shell needs a WebSocket connection")
	}
	a := appOf(c)
	if a.CurrentDeployID == nil {
		return fiber.NewError(fiber.StatusConflict, "app has not been deployed yet")
	}
	dep, err := s.Store.DeployByID(c.Context(), a.ID, *a.CurrentDeployID)
	if err != nil {
		return err
	}
	shell := c.Query(QUERY_SHELL, DEFAULT_SHELL)
	if _, ok := shellCommands[shell]; !ok {
		return badRequest(errors.New("shell must be sh or bash"))
	}
	c.Locals(KEY_LOCAL_SHELL, shellRequest{
		app: a, containerID: dep.ContainerID, shell: shell,
		cols:  terminalSize(c.Query(QUERY_COLS), DEFAULT_TERMINAL_COLS, MAXIMUM_TERMINAL_COLS),
		rows:  terminalSize(c.Query(QUERY_ROWS), DEFAULT_TERMINAL_ROWS, MAXIMUM_TERMINAL_ROWS),
		audit: s.auditBase(c, &a),
	})
	return c.Next()
}

func (s *Server) recordShell(req shellRequest, action, outcome string, detail map[string]any) {
	e := req.audit
	e.Action, e.Outcome, e.Target, e.Detail = action, outcome, shortContainer(req.containerID), detail
	if err := s.Store.RecordAudit(context.Background(), e); err != nil {
		s.Log.Error("record audit event", "action", action, "err", err)
	}
}

func shortContainer(id string) string {
	if len(id) > LENGTH_CONTAINER_ID_SHORT {
		return id[:LENGTH_CONTAINER_ID_SHORT]
	}
	return id
}

func sendControl(conn *websocket.Conn, msg map[string]any) {
	js, _ := json.Marshal(msg)
	conn.WriteMessage(websocket.TextMessage, js)
}

// Binary frames carry terminal bytes both ways; text frames carry JSON
// control messages ({"type":"resize","cols":..,"rows":..} from the client,
// {"type":"exit","code":..} from the server). Only session metadata is
// audited, never keystrokes (ADR 0025).
func (s *Server) shell(conn *websocket.Conn) {
	req := conn.Locals(KEY_LOCAL_SHELL).(shellRequest)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sess, err := s.Deployer.RT.Exec(ctx, req.containerID, shellCommands[req.shell], req.cols, req.rows)
	if err != nil {
		reason := "could not start the shell"
		if errors.Is(err, runtime.ErrNotFound) {
			reason = "the app's container is not running"
		}
		s.recordShell(req, ACTION_SHELL_OPEN, OUTCOME_FAILED, map[string]any{"shell": req.shell, "reason": reason})
		sendControl(conn, map[string]any{"type": MESSAGE_ERROR, "message": reason})
		return
	}
	defer sess.Close()
	started := time.Now()
	s.recordShell(req, ACTION_SHELL_OPEN, OUTCOME_OK, map[string]any{"shell": req.shell})
	s.Log.Info("web shell opened", "app", req.app.Name, "container", shortContainer(req.containerID))

	exitCode := make(chan int, 1)
	go func() {
		buf := make([]byte, SIZE_SHELL_READ_BUFFER)
		for {
			n, err := sess.Read(buf)
			if n > 0 && conn.WriteMessage(websocket.BinaryMessage, buf[:n]) != nil {
				break
			}
			if err != nil {
				break
			}
		}
		code, err := sess.ExitCode(context.Background())
		if err != nil {
			code = -1
		}
		exitCode <- code
		sendControl(conn, map[string]any{"type": MESSAGE_EXIT, "code": code})
		conn.Close()
	}()

read:
	for {
		conn.SetReadDeadline(time.Now().Add(DURATION_SHELL_IDLE))
		kind, data, err := conn.ReadMessage()
		if err != nil {
			break
		}
		switch kind {
		case websocket.BinaryMessage:
			if _, err := sess.Write(data); err != nil {
				break read
			}
		case websocket.TextMessage:
			var msg struct {
				Type string `json:"type"`
				Cols uint   `json:"cols"`
				Rows uint   `json:"rows"`
			}
			if json.Unmarshal(data, &msg) == nil && msg.Type == MESSAGE_RESIZE {
				sess.Resize(ctx, min(msg.Cols, MAXIMUM_TERMINAL_COLS), min(msg.Rows, MAXIMUM_TERMINAL_ROWS))
			}
		}
	}
	sess.Close()
	detail := map[string]any{"shell": req.shell, "duration_seconds": int(time.Since(started).Seconds())}
	select {
	case code := <-exitCode:
		detail["exit_code"] = code
	case <-time.After(DURATION_SHELL_CLEANUP):
	}
	s.recordShell(req, ACTION_SHELL_CLOSE, OUTCOME_OK, detail)
	s.Log.Info("web shell closed", "app", req.app.Name, "seconds", detail["duration_seconds"])
}
