package api

import (
	"errors"

	"github.com/gofiber/fiber/v3"
)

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
	a := appOf(c)
	if err := s.Store.SetRegistryAuth(c.Context(), a.ID, body.Username, body.Password); err != nil {
		return err
	}
	s.audit(c, ACTION_REGISTRY_SET, OUTCOME_OK, &a, "", map[string]any{"username": body.Username})
	return c.SendStatus(fiber.StatusNoContent)
}

func (s *Server) deleteRegistry(c fiber.Ctx) error {
	a := appOf(c)
	if err := s.Store.SetRegistryAuth(c.Context(), a.ID, "", ""); err != nil {
		return err
	}
	s.audit(c, ACTION_REGISTRY_CLEAR, OUTCOME_OK, &a, "", nil)
	return c.SendStatus(fiber.StatusNoContent)
}
