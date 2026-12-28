package api

import (
	"errors"
	"net"
	"net/url"
	"strings"

	"github.com/alperb/daemontty/internal/secrets"
	"github.com/alperb/daemontty/internal/store"
	"github.com/gofiber/fiber/v3"
)

const (
	PREFIX_BEARER = "Bearer "

	KEY_LOCAL_APP   = "app"
	KEY_LOCAL_TOKEN = "token"
)

// One message for every token failure, so a token holder cannot probe which
// app names exist.
var errBadToken = fiber.NewError(fiber.StatusUnauthorized, "invalid deploy token for this app")

func (s *Server) requireAdmin(c fiber.Ctx) error {
	if err := s.checkAdmin(c); err != nil {
		return err
	}
	return c.Next()
}

func (s *Server) checkAdmin(c fiber.Ctx) error {
	v := c.Cookies(NAME_COOKIE_SESSION)
	if v == "" {
		return fiber.NewError(fiber.StatusUnauthorized, "admin login required")
	}
	ok, err := s.Store.ValidSession(c.Context(), secrets.HashToken(v))
	if err != nil {
		return err
	}
	if !ok {
		return fiber.NewError(fiber.StatusUnauthorized, "session expired; log in again")
	}
	// SameSite=Strict already blocks cross-site cookies in modern browsers;
	// this covers older ones and same-site subdomains.
	if c.Method() != fiber.MethodGet && c.Method() != fiber.MethodHead {
		if origin := c.Get(fiber.HeaderOrigin); origin != "" && !s.sameOrigin(origin) {
			return fiber.NewError(fiber.StatusForbidden, "cross-origin request refused")
		}
	}
	c.Locals(KEY_LOCAL_ADMIN, true)
	return nil
}

func (s *Server) sameOrigin(origin string) bool {
	u, err := url.Parse(origin)
	return err == nil && u.Scheme == "https" && u.Host == s.AdminDomain
}

func (s *Server) loadApp(c fiber.Ctx) error {
	app, err := s.Store.AppByName(c.Context(), c.Params("name"))
	if errors.Is(err, store.ErrNotFound) {
		return fiber.NewError(fiber.StatusNotFound, "app not found")
	}
	if err != nil {
		return err
	}
	c.Locals(KEY_LOCAL_APP, app)
	return c.Next()
}

// Deploy tokens may only reach the routes this middleware guards, and only
// for their own app. Without a bearer token the caller must be the admin.
func (s *Server) tokenOrAdmin(c fiber.Ctx) error {
	authz := c.Get(fiber.HeaderAuthorization)
	if authz == "" {
		if err := s.checkAdmin(c); err != nil {
			return err
		}
		return s.loadApp(c)
	}
	plain, ok := strings.CutPrefix(authz, PREFIX_BEARER)
	if !ok || !strings.HasPrefix(plain, secrets.PREFIX_TOKEN) {
		return errBadToken
	}
	tok, err := s.Store.TokenByHash(c.Context(), secrets.HashToken(plain))
	if errors.Is(err, store.ErrNotFound) {
		return errBadToken
	}
	if err != nil {
		return err
	}
	app, err := s.Store.AppByName(c.Context(), c.Params("name"))
	if errors.Is(err, store.ErrNotFound) || (err == nil && app.ID != tok.AppID) {
		s.Log.Warn("deploy token used for another app", "token", tok.ID, "path", c.Path())
		c.Locals(KEY_LOCAL_TOKEN, tok)
		var target *store.App
		if err == nil {
			target = &app
		}
		s.audit(c, ACTION_TOKEN_REJECTED, OUTCOME_DENIED, target, "", map[string]any{"requested_app": c.Params("name"), "path": c.Path()})
		return errBadToken
	}
	if err != nil {
		return err
	}
	c.Locals(KEY_LOCAL_APP, app)
	c.Locals(KEY_LOCAL_TOKEN, tok)
	return c.Next()
}

// Behind Caddy every request arrives from loopback. Caddy discards
// client-supplied X-Forwarded-For and appends the real peer, so the last
// entry is the only trustworthy one.
func clientIP(c fiber.Ctx) string {
	remote := c.RequestCtx().RemoteIP()
	if remote.IsLoopback() {
		if xff := c.Get(fiber.HeaderXForwardedFor); xff != "" {
			parts := strings.Split(xff, ",")
			if ip := net.ParseIP(strings.TrimSpace(parts[len(parts)-1])); ip != nil {
				return ip.String()
			}
		}
	}
	return remote.String()
}
