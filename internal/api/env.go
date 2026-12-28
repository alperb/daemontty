package api

import (
	"fmt"
	"maps"
	"slices"

	"github.com/alperb/daemontty/internal/validate"
	"github.com/gofiber/fiber/v3"
)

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
