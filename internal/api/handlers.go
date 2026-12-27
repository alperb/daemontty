package api

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"unicode"

	"github.com/gofiber/fiber/v3"

	"github.com/alperb/daemontty/internal/deploy"
	"github.com/alperb/daemontty/internal/secrets"
	"github.com/alperb/daemontty/internal/store"
	"github.com/alperb/daemontty/internal/validate"
)

const (
	LENGTH_TOKEN_NAME_MAXIMUM = 64
	COUNT_DEPLOYS_LISTED      = 50

	TRIGGER_API   = "api"
	TRIGGER_ADMIN = "admin"

	QUERY_WAIT       = "wait"
	QUERY_WAIT_FALSE = "false"
)

func appOf(c fiber.Ctx) store.App { return fiber.Locals[store.App](c, KEY_LOCAL_APP) }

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
		return badRequest(errors.New("domain is reserved for the DaemonTTY admin UI"))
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
	if a.Domain != oldDomain {
		if err := s.Deployer.Reconcile(c.Context()); err != nil {
			return fmt.Errorf("route new domain: %w", err)
		}
	}
	return c.JSON(fiber.Map{"app": a, "note": "port and health path apply from the next deploy"})
}

func (s *Server) deleteApp(c fiber.Ctx) error {
	a := appOf(c)
	if err := s.Deployer.DeleteApp(c.Context(), a); err != nil {
		return err
	}
	s.Log.Info("app deleted", "app", a.Name)
	return c.SendStatus(fiber.StatusNoContent)
}

func (s *Server) getEnv(c fiber.Ctx) error {
	env, err := s.Store.Env(c.Context(), appOf(c).ID)
	if err != nil {
		return err
	}
	return c.JSON(fiber.Map{"env": env})
}

func validateEnv(env map[string]string) error {
	for k, v := range env {
		if err := validate.EnvKey(k); err != nil {
			return badRequest(err)
		}
		if err := validate.EnvValue(v); err != nil {
			return badRequest(fmt.Errorf("%s: %w", k, err))
		}
	}
	return nil
}

func (s *Server) putEnv(c fiber.Ctx) error {
	var body struct {
		Env map[string]string `json:"env"`
	}
	if err := decodeJSON(c, &body); err != nil {
		return err
	}
	if err := validateEnv(body.Env); err != nil {
		return err
	}
	if err := s.Store.ReplaceEnv(c.Context(), appOf(c).ID, body.Env); err != nil {
		return err
	}
	return c.JSON(fiber.Map{"env_keys": slices.Sorted(maps.Keys(body.Env)), "note": "applies from the next deploy"})
}

func (s *Server) putRegistry(c fiber.Ctx) error {
	var body struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decodeJSON(c, &body); err != nil {
		return err
	}
	if body.Username == "" || body.Password == "" {
		return badRequest(errors.New("username and password are required"))
	}
	if err := s.Store.SetRegistryAuth(c.Context(), appOf(c).ID, body.Username, body.Password); err != nil {
		return err
	}
	return c.SendStatus(fiber.StatusNoContent)
}

func (s *Server) deleteRegistry(c fiber.Ctx) error {
	if err := s.Store.SetRegistryAuth(c.Context(), appOf(c).ID, "", ""); err != nil {
		return err
	}
	return c.SendStatus(fiber.StatusNoContent)
}

func (s *Server) listTokens(c fiber.Ctx) error {
	toks, err := s.Store.ListTokens(c.Context(), appOf(c).ID)
	if err != nil {
		return err
	}
	return c.JSON(fiber.Map{"tokens": toks})
}

func validTokenName(n string) bool {
	if n == "" || len(n) > LENGTH_TOKEN_NAME_MAXIMUM {
		return false
	}
	for _, r := range n {
		if !unicode.IsPrint(r) {
			return false
		}
	}
	return true
}

func (s *Server) createToken(c fiber.Ctx) error {
	var body struct {
		Name string `json:"name"`
	}
	if err := decodeJSON(c, &body); err != nil {
		return err
	}
	if !validTokenName(body.Name) {
		return badRequest(fmt.Errorf("token name must be 1-%d printable characters", LENGTH_TOKEN_NAME_MAXIMUM))
	}
	a := appOf(c)
	plain, hash := secrets.NewToken(secrets.PREFIX_TOKEN)
	tok, err := s.Store.CreateToken(c.Context(), a.ID, body.Name, hash)
	if err != nil {
		return err
	}
	s.Log.Info("deploy token created", "app", a.Name, "token", tok.ID, "name", tok.Name)
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{
		"token":  tok,
		"secret": plain,
		"note":   "store this secret now (e.g. as DTY_TOKEN in CI); it is never shown again",
	})
}

func (s *Server) revokeToken(c fiber.Ctx) error {
	id, err := strconv.ParseInt(c.Params("id"), 10, 64)
	if err != nil {
		return fiber.NewError(fiber.StatusNotFound, "token not found")
	}
	a := appOf(c)
	if err := s.Store.RevokeToken(c.Context(), a.ID, id); errors.Is(err, store.ErrNotFound) {
		return fiber.NewError(fiber.StatusNotFound, "token not found or already revoked")
	} else if err != nil {
		return err
	}
	s.Log.Info("deploy token revoked", "app", a.Name, "token", id)
	return c.SendStatus(fiber.StatusNoContent)
}

func (s *Server) listDeploys(c fiber.Ctx) error {
	deps, err := s.Store.ListDeploys(c.Context(), appOf(c).ID, COUNT_DEPLOYS_LISTED)
	if err != nil {
		return err
	}
	return c.JSON(fiber.Map{"deploys": deps})
}

func (s *Server) getDeploy(c fiber.Ctx) error {
	id, err := strconv.ParseInt(c.Params("id"), 10, 64)
	if err != nil {
		return fiber.NewError(fiber.StatusNotFound, "deploy not found")
	}
	d, err := s.Store.DeployByID(c.Context(), appOf(c).ID, id)
	if errors.Is(err, store.ErrNotFound) {
		return fiber.NewError(fiber.StatusNotFound, "deploy not found")
	}
	if err != nil {
		return err
	}
	return c.JSON(fiber.Map{"deploy": d})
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
	return c.SendStatus(fiber.StatusNoContent)
}

func (s *Server) deploy(c fiber.Ctx) error {
	var body struct {
		Image string            `json:"image"`
		Env   map[string]string `json:"env"`
	}
	if err := decodeJSON(c, &body); err != nil {
		return err
	}
	image, err := validate.Image(body.Image)
	if err != nil {
		return badRequest(err)
	}
	if err := validateEnv(body.Env); err != nil {
		return err
	}
	a := appOf(c)
	req := deploy.Request{Image: image, Env: body.Env, Trigger: TRIGGER_ADMIN}
	if tok, ok := c.Locals(KEY_LOCAL_TOKEN).(store.Token); ok {
		req.Trigger, req.TokenID = TRIGGER_API, &tok.ID
	}
	dep, done, err := s.Deployer.Start(c.Context(), a, req)
	if err != nil {
		return err
	}
	s.Log.Info("deploy started", "app", a.Name, "deploy", dep.ID, "image", image, "trigger", req.Trigger)
	if c.Query(QUERY_WAIT) == QUERY_WAIT_FALSE {
		return c.Status(fiber.StatusAccepted).JSON(fiber.Map{
			"deploy":     dep,
			"status_url": fmt.Sprintf("/api/apps/%s/deploys/%d", a.Name, dep.ID),
		})
	}
	final := <-done
	if final.Status != store.StatusSucceeded {
		return c.Status(fiber.StatusUnprocessableEntity).JSON(fiber.Map{"deploy": final, "error": final.Error})
	}
	return c.JSON(fiber.Map{"deploy": final})
}
