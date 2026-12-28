package api

import (
	"errors"
	"fmt"
	"strconv"
	"unicode"

	"github.com/alperb/daemontty/internal/secrets"
	"github.com/alperb/daemontty/internal/store"
	"github.com/gofiber/fiber/v3"
)

const LENGTH_TOKEN_NAME_MAXIMUM = 64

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
	s.audit(c, ACTION_TOKEN_CREATE, OUTCOME_OK, &a, id(tok.ID), map[string]any{"name": tok.Name})
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{
		"token":  tok,
		"secret": plain,
		"note":   "store this secret now (e.g. as DTY_TOKEN in CI); it is never shown again",
	})
}

func (s *Server) revokeToken(c fiber.Ctx) error {
	tokenID, err := strconv.ParseInt(c.Params("id"), 10, 64)
	if err != nil {
		return fiber.NewError(fiber.StatusNotFound, "token not found")
	}
	a := appOf(c)
	if err := s.Store.RevokeToken(c.Context(), a.ID, tokenID); errors.Is(err, store.ErrNotFound) {
		return fiber.NewError(fiber.StatusNotFound, "token not found or already revoked")
	} else if err != nil {
		return err
	}
	s.Log.Info("deploy token revoked", "app", a.Name, "token", tokenID)
	s.audit(c, ACTION_TOKEN_REVOKE, OUTCOME_OK, &a, id(tokenID), nil)
	return c.SendStatus(fiber.StatusNoContent)
}
