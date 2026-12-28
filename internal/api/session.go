package api

import (
	"errors"
	"time"

	"github.com/alperb/daemontty/internal/secrets"
	"github.com/alperb/daemontty/internal/store"
	"github.com/gofiber/fiber/v3"
)

const (
	NAME_COOKIE_SESSION = "dty_session"
	DURATION_SESSION    = 7 * 24 * time.Hour
)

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
