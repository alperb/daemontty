package api

import (
	"errors"
	"net"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/alperb/daemontty/internal/secrets"
	"github.com/alperb/daemontty/internal/store"
)

const (
	NAME_COOKIE_SESSION = "dty_session"
	DURATION_SESSION    = 7 * 24 * time.Hour
	PREFIX_BEARER       = "Bearer "

	KEY_LOCAL_APP   = "app"
	KEY_LOCAL_TOKEN = "token"
)

// One message for every token failure, so a token holder cannot probe which
// app names exist.
var errBadToken = fiber.NewError(fiber.StatusUnauthorized, "invalid deploy token for this app")

func (s *Server) login(c fiber.Ctx) error {
	ip := clientIP(c)
	if !s.limiter.allow(ip) {
		return fiber.NewError(fiber.StatusTooManyRequests, "too many failed logins; try again later")
	}
	var body struct {
		Password string `json:"password"`
	}
	if err := decodeJSON(c, &body); err != nil {
		return err
	}
	hash, err := s.Store.AdminPasswordHash(c.Context())
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	if hash == "" || !secrets.CheckPassword(hash, body.Password) {
		s.limiter.fail(ip)
		s.Log.Warn("failed admin login", "ip", ip)
		return fiber.NewError(fiber.StatusUnauthorized, "wrong password")
	}
	plain, h := secrets.NewToken("")
	if err := s.Store.CreateSession(c.Context(), h, DURATION_SESSION); err != nil {
		return err
	}
	c.Cookie(&fiber.Cookie{
		Name: NAME_COOKIE_SESSION, Value: plain, Path: "/",
		MaxAge: int(DURATION_SESSION.Seconds()), Secure: true, HTTPOnly: true, SameSite: fiber.CookieSameSiteStrictMode,
	})
	s.Log.Info("admin login", "ip", ip)
	return c.SendStatus(fiber.StatusNoContent)
}

func (s *Server) logout(c fiber.Ctx) error {
	if v := c.Cookies(NAME_COOKIE_SESSION); v != "" {
		if err := s.Store.DeleteSession(c.Context(), secrets.HashToken(v)); err != nil {
			return err
		}
	}
	c.Cookie(&fiber.Cookie{Name: NAME_COOKIE_SESSION, Value: "", Path: "/", MaxAge: -1, Secure: true, HTTPOnly: true, SameSite: fiber.CookieSameSiteStrictMode})
	return c.SendStatus(fiber.StatusNoContent)
}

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

// The global cap stops a password spray spread over many IPs.
type loginLimiter struct {
	mu     sync.Mutex
	now    func() time.Time
	byIP   map[string]*window
	global window
}

type window struct {
	count int
	reset time.Time
}

const (
	DURATION_LOGIN_WINDOW               = 15 * time.Minute
	COUNT_LOGIN_FAILURES_PER_IP_MAXIMUM = 10
	COUNT_LOGIN_FAILURES_GLOBAL_MAXIMUM = 100
)

func newLoginLimiter(now func() time.Time) *loginLimiter {
	return &loginLimiter{now: now, byIP: map[string]*window{}}
}

func (w *window) expired(now time.Time) bool { return !now.Before(w.reset) }

func (l *loginLimiter) allow(ip string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if !l.global.expired(now) && l.global.count >= COUNT_LOGIN_FAILURES_GLOBAL_MAXIMUM {
		return false
	}
	w, ok := l.byIP[ip]
	return !ok || w.expired(now) || w.count < COUNT_LOGIN_FAILURES_PER_IP_MAXIMUM
}

func (l *loginLimiter) fail(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if l.global.expired(now) {
		l.global = window{reset: now.Add(DURATION_LOGIN_WINDOW)}
	}
	l.global.count++
	w, ok := l.byIP[ip]
	if !ok || w.expired(now) {
		w = &window{reset: now.Add(DURATION_LOGIN_WINDOW)}
		l.byIP[ip] = w
	}
	w.count++
	for k, v := range l.byIP {
		if v.expired(now) {
			delete(l.byIP, k)
		}
	}
}
