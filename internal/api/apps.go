package api

import (
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/alperb/daemontty/internal/store"
	"github.com/alperb/daemontty/internal/validate"
	"github.com/gofiber/fiber/v3"
)

func (s *Server) listApps(c fiber.Ctx) error {
	apps, err := s.Store.ListApps(c.Context())
	if err != nil {
		return err
	}
	return c.JSON(fiber.Map{"apps": apps})
}

type appSettings struct {
	Domain     *string `json:"domain"`
	Port       *int    `json:"port"`
	HealthPath *string `json:"health_path"`
}

func (s *Server) validateSettings(a store.App) error {
	if err := validate.Domain(a.Domain); err != nil {
		return badRequest(err)
	}
	if a.Domain == s.AdminDomain {
		return badRequest(errors.New("domain is reserved for the daemontty admin UI"))
	}
	if err := validate.Port(a.Port); err != nil {
		return badRequest(err)
	}
	if err := validate.HealthPath(a.HealthPath); err != nil {
		return badRequest(err)
	}
	return nil
}

func conflictOr(err error) error {
	if errors.Is(err, store.ErrConflict) {
		return fiber.NewError(fiber.StatusConflict, "an app with this name or domain already exists")
	}
	return err
}

func (s *Server) createApp(c fiber.Ctx) error {
	var body struct {
		Name string `json:"name"`
		appSettings
	}
	if err := decodeJSON(c, &body); err != nil {
		return err
	}
	if err := validate.AppName(body.Name); err != nil {
		return badRequest(err)
	}
	if body.Domain == nil || body.Port == nil {
		return badRequest(errors.New("domain and port are required"))
	}
	a := store.App{Name: body.Name, Domain: *body.Domain, Port: *body.Port}
	if body.HealthPath != nil {
		a.HealthPath = *body.HealthPath
	}
	if err := s.validateSettings(a); err != nil {
		return err
	}
	a, err := s.Store.CreateApp(c.Context(), a)
	if err != nil {
		return conflictOr(err)
	}
	s.Log.Info("app created", "app", a.Name, "domain", a.Domain)
	s.audit(c, ACTION_APP_CREATE, OUTCOME_OK, &a, "", map[string]any{"domain": a.Domain, "port": a.Port, "health_path": a.HealthPath})
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"app": a})
}

func (s *Server) getApp(c fiber.Ctx) error {
	a := appOf(c)
	st, err := s.Deployer.AppStatus(c.Context(), a)
	if err != nil {
		return err
	}
	env, err := s.Store.Env(c.Context(), a.ID)
	if err != nil {
		return err
	}
	return c.JSON(fiber.Map{"app": a, "status": st, "env_keys": slices.Sorted(maps.Keys(env))})
}

func (s *Server) updateApp(c fiber.Ctx) error {
	var body appSettings
	if err := decodeJSON(c, &body); err != nil {
		return err
	}
	a := appOf(c)
	before := a
	oldDomain := a.Domain
	if body.Domain != nil {
		a.Domain = *body.Domain
	}
	if body.Port != nil {
		a.Port = *body.Port
	}
	if body.HealthPath != nil {
		a.HealthPath = *body.HealthPath
	}
	if err := s.validateSettings(a); err != nil {
		return err
	}
	a, err := s.Store.UpdateApp(c.Context(), a)
	if err != nil {
		return conflictOr(err)
	}
	s.audit(c, ACTION_APP_UPDATE, OUTCOME_OK, &a, "", settingsDiff(before, a))
	if a.Domain != oldDomain {
		if err := s.Deployer.Reconcile(c.Context()); err != nil {
			return fmt.Errorf("route new domain: %w", err)
		}
	}
	return c.JSON(fiber.Map{"app": a, "note": "port and health path apply from the next deploy"})
}

func settingsDiff(before, after store.App) map[string]any {
	changed := map[string]any{}
	note := func(name string, from, to any) {
		if from != to {
			changed[name] = map[string]any{"from": from, "to": to}
		}
	}
	note("domain", before.Domain, after.Domain)
	note("port", before.Port, after.Port)
	note("health_path", before.HealthPath, after.HealthPath)
	return changed
}

func (s *Server) deleteApp(c fiber.Ctx) error {
	a := appOf(c)
	if err := s.Deployer.DeleteApp(c.Context(), a); err != nil {
		return err
	}
	s.Log.Info("app deleted", "app", a.Name)
	s.audit(c, ACTION_APP_DELETE, OUTCOME_OK, &a, "", nil)
	return c.SendStatus(fiber.StatusNoContent)
}

func (s *Server) restart(c fiber.Ctx) error {
	a := appOf(c)
	if a.CurrentDeployID == nil {
		return fiber.NewError(fiber.StatusConflict, "app has not been deployed yet")
	}
	if err := s.Deployer.Restart(c.Context(), a); err != nil {
		return err
	}
	s.Log.Info("app restarted", "app", a.Name)
	s.audit(c, ACTION_APP_RESTART, OUTCOME_OK, &a, "", nil)
	return c.SendStatus(fiber.StatusNoContent)
}
