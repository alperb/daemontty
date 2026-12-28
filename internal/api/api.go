// Package api is dtyd's HTTP surface (ADRs 0019, 0021, 0022).
package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"github.com/alperb/daemontty/internal/deploy"
	"github.com/alperb/daemontty/internal/store"
	"github.com/alperb/daemontty/web"
	"github.com/gofiber/contrib/v3/websocket"
	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/recover"
	"github.com/gofiber/fiber/v3/middleware/static"
)

const (
	NAME_APP              = "dtyd"
	SIZE_BODY_MAXIMUM     = 1 << 20
	DURATION_READ_TIMEOUT = 30 * time.Second
	DURATION_IDLE_TIMEOUT = 2 * time.Minute
)

type Server struct {
	Store       *store.Store
	Deployer    *deploy.Deployer
	AdminDomain string
	Log         *slog.Logger
	// Must exceed the deploy timeout: deploy requests block until the deploy ends.
	WriteTimeout time.Duration
	// When false the shell route is not registered at all (ADR 0025).
	EnableShell bool

	limiter *loginLimiter
}

func (s *Server) App() *fiber.App {
	s.limiter = newLoginLimiter(time.Now)
	app := fiber.New(fiber.Config{
		AppName: NAME_APP,
		// Handlers hand request values to deploy goroutines that outlive the
		// request; fasthttp would otherwise recycle the underlying buffers.
		Immutable:    true,
		BodyLimit:    SIZE_BODY_MAXIMUM,
		ReadTimeout:  DURATION_READ_TIMEOUT,
		WriteTimeout: s.WriteTimeout,
		IdleTimeout:  DURATION_IDLE_TIMEOUT,
		ErrorHandler: s.errorHandler,
	})
	app.Use(recover.New(), securityHeaders)

	app.Get("/healthz", func(c fiber.Ctx) error { return c.SendString("ok") })
	app.Post("/api/login", s.login)
	app.Post("/api/logout", s.logout)

	admin := s.requireAdmin
	app.Get("/api/apps", admin, s.listApps)
	app.Post("/api/apps", admin, s.createApp)
	app.Get("/api/apps/:name", admin, s.loadApp, s.getApp)
	app.Patch("/api/apps/:name", admin, s.loadApp, s.updateApp)
	app.Delete("/api/apps/:name", admin, s.loadApp, s.deleteApp)
	app.Get("/api/apps/:name/env", admin, s.loadApp, s.getEnv)
	app.Put("/api/apps/:name/env", admin, s.loadApp, s.putEnv)
	app.Put("/api/apps/:name/registry", admin, s.loadApp, s.putRegistry)
	app.Delete("/api/apps/:name/registry", admin, s.loadApp, s.deleteRegistry)
	app.Get("/api/apps/:name/tokens", admin, s.loadApp, s.listTokens)
	app.Post("/api/apps/:name/tokens", admin, s.loadApp, s.createToken)
	app.Delete("/api/apps/:name/tokens/:id", admin, s.loadApp, s.revokeToken)
	app.Get("/api/apps/:name/deploys", admin, s.loadApp, s.listDeploys)
	app.Post("/api/apps/:name/restart", admin, s.loadApp, s.restart)
	app.Get("/api/audit", admin, s.listAudit)
	app.Get("/api/apps/:name/logs", admin, s.loadApp, s.streamAppLogs)
	if s.EnableShell {
		// Browsers send cookies on cross-site WebSocket upgrades, so the
		// origin allow-list is what stops another site opening a shell.
		app.Get("/api/apps/:name/shell", admin, s.loadApp, s.prepareShell,
			websocket.New(s.shell, websocket.Config{Origins: []string{"https://" + s.AdminDomain}}))
	}

	app.Post("/api/apps/:name/deploy", s.tokenOrAdmin, s.deploy)
	app.Post("/api/apps/:name/rollback", s.tokenOrAdmin, s.rollback)
	app.Get("/api/apps/:name/deploys/:id", s.tokenOrAdmin, s.getDeploy)
	app.Get("/api/apps/:name/deploys/:id/log", s.tokenOrAdmin, s.streamDeployLog)

	app.Use("/api", func(c fiber.Ctx) error { return fiber.ErrNotFound })
	app.Use("/", static.New("", static.Config{FS: web.FS}))
	return app
}

func securityHeaders(c fiber.Ctx) error {
	c.Set("X-Content-Type-Options", "nosniff")
	c.Set("X-Frame-Options", "DENY")
	c.Set("Referrer-Policy", "no-referrer")
	c.Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'")
	c.Set("Cache-Control", "no-store")
	return c.Next()
}

func (s *Server) errorHandler(c fiber.Ctx, err error) error {
	code, msg := fiber.StatusInternalServerError, "internal error"
	var fe *fiber.Error
	if errors.As(err, &fe) {
		code, msg = fe.Code, fe.Message
	} else {
		s.Log.Error("request failed", "method", c.Method(), "path", c.Path(), "err", err)
	}
	return c.Status(code).JSON(fiber.Map{"error": msg})
}

func decodeJSON(c fiber.Ctx, v any) error {
	if !bytes.HasPrefix(bytes.ToLower([]byte(c.Get(fiber.HeaderContentType))), []byte(fiber.MIMEApplicationJSON)) {
		return fiber.NewError(fiber.StatusUnsupportedMediaType, "Content-Type must be application/json")
	}
	dec := json.NewDecoder(bytes.NewReader(c.Body()))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid JSON body: "+err.Error())
	}
	return nil
}

func badRequest(err error) error { return fiber.NewError(fiber.StatusBadRequest, err.Error()) }

func appOf(c fiber.Ctx) store.App { return fiber.Locals[store.App](c, KEY_LOCAL_APP) }
