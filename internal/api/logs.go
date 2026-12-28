package api

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/alperb/daemontty/internal/runtime"
	"github.com/alperb/daemontty/internal/store"
	"github.com/gofiber/fiber/v3"
)

const (
	MIME_EVENT_STREAM = "text/event-stream"

	EVENT_LOG  = "log"
	EVENT_DONE = "done"

	QUERY_TAIL   = "tail"
	QUERY_FOLLOW = "follow"

	COUNT_LOG_TAIL_DEFAULT = 200
	COUNT_LOG_TAIL_MAXIMUM = 5000

	// Keeps proxies from closing an idle stream and reveals a gone client,
	// whose next flush fails.
	DURATION_SSE_HEARTBEAT = 15 * time.Second
)

func sseHeaders(c fiber.Ctx) {
	c.Set(fiber.HeaderContentType, MIME_EVENT_STREAM)
	c.Set(fiber.HeaderCacheControl, "no-store")
	c.Set("X-Accel-Buffering", "no")
}

// One event per line: SSE data may not contain raw newlines.
func writeLines(w *bufio.Writer, event, text string) error {
	for _, line := range strings.Split(strings.TrimRight(text, "\n"), "\n") {
		if line == "" {
			continue
		}
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, line)
	}
	return w.Flush()
}

func heartbeat(w *bufio.Writer) error {
	w.WriteString(": keep-alive\n\n")
	return w.Flush()
}

func (s *Server) streamDeployLog(c fiber.Ctx) error {
	deployID, err := strconv.ParseInt(c.Params("id"), 10, 64)
	if err != nil {
		return fiber.NewError(fiber.StatusNotFound, "deploy not found")
	}
	a := appOf(c)
	dep, err := s.Store.DeployByID(c.Context(), a.ID, deployID)
	if errors.Is(err, store.ErrNotFound) {
		return fiber.NewError(fiber.StatusNotFound, "deploy not found")
	}
	if err != nil {
		return err
	}
	snapshot, chunks, cancel, live := s.Deployer.FollowLog(dep.ID)
	if !live {
		snapshot = dep.Log
	}
	sseHeaders(c)
	return c.SendStreamWriter(func(w *bufio.Writer) {
		defer cancel()
		if writeLines(w, EVENT_LOG, snapshot) != nil {
			return
		}
		if live {
			tick := time.NewTicker(DURATION_SSE_HEARTBEAT)
			defer tick.Stop()
		follow:
			for {
				select {
				case chunk, ok := <-chunks:
					if !ok {
						break follow
					}
					if writeLines(w, EVENT_LOG, chunk) != nil {
						return
					}
				case <-tick.C:
					if heartbeat(w) != nil {
						return
					}
				}
			}
		}
		final, err := s.Store.DeployByID(context.Background(), a.ID, dep.ID)
		if err != nil {
			final = dep
		}
		done, _ := json.Marshal(map[string]any{"id": final.ID, "status": final.Status, "error": final.Error})
		writeLines(w, EVENT_DONE, string(done))
	})
}

func (s *Server) streamAppLogs(c fiber.Ctx) error {
	a := appOf(c)
	if a.CurrentDeployID == nil {
		return fiber.NewError(fiber.StatusConflict, "app has not been deployed yet")
	}
	dep, err := s.Store.DeployByID(c.Context(), a.ID, *a.CurrentDeployID)
	if err != nil {
		return err
	}
	tail := COUNT_LOG_TAIL_DEFAULT
	if n, err := strconv.Atoi(c.Query(QUERY_TAIL)); err == nil && n >= 0 {
		tail = min(n, COUNT_LOG_TAIL_MAXIMUM)
	}
	follow := c.Query(QUERY_FOLLOW) != "false"

	// The stream outlives this handler, so it gets its own context, cancelled
	// when the client goes away.
	ctx, cancel := context.WithCancel(context.Background())
	lines, err := s.Deployer.RT.Logs(ctx, dep.ContainerID, tail, follow)
	if errors.Is(err, runtime.ErrNotFound) {
		cancel()
		return fiber.NewError(fiber.StatusConflict, "the app's container is not running")
	}
	if err != nil {
		cancel()
		return err
	}
	sseHeaders(c)
	return c.SendStreamWriter(func(w *bufio.Writer) {
		defer cancel()
		tick := time.NewTicker(DURATION_SSE_HEARTBEAT)
		defer tick.Stop()
		for {
			select {
			case l, ok := <-lines:
				if !ok {
					return
				}
				if writeLines(w, l.Stream, l.Text) != nil {
					return
				}
			case <-tick.C:
				if heartbeat(w) != nil {
					return
				}
			}
		}
	})
}
