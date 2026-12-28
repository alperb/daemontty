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

// Key names only: values are secrets and never reach the audit log.
func envDiff(old, updated map[string]string) map[string]any {
	added, removed, changed := []string{}, []string{}, []string{}
	for k, v := range updated {
		prev, ok := old[k]
		switch {
		case !ok:
			added = append(added, k)
		case prev != v:
			changed = append(changed, k)
		}
	}
	for k := range old {
		if _, ok := updated[k]; !ok {
			removed = append(removed, k)
		}
	}
	slices.Sort(added)
	slices.Sort(removed)
	slices.Sort(changed)
	return map[string]any{"added": added, "removed": removed, "changed": changed}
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
	a := appOf(c)
	old, err := s.Store.Env(c.Context(), a.ID)
	if err != nil {
		return err
	}
	if err := s.Store.ReplaceEnv(c.Context(), a.ID, body.Env); err != nil {
		return err
	}
	s.audit(c, ACTION_ENV_REPLACE, OUTCOME_OK, &a, "", envDiff(old, body.Env))
	return c.JSON(fiber.Map{"env_keys": slices.Sorted(maps.Keys(body.Env)), "note": "applies from the next deploy"})
}
