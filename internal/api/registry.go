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
