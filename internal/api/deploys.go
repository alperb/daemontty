package api

import (
	"errors"
	"fmt"
	"strconv"

	"github.com/alperb/daemontty/internal/deploy"
	"github.com/alperb/daemontty/internal/store"
	"github.com/alperb/daemontty/internal/validate"
	"github.com/gofiber/fiber/v3"
)

const (
	COUNT_DEPLOYS_LISTED = 50

	TRIGGER_API   = "api"
	TRIGGER_ADMIN = "admin"

	QUERY_WAIT       = "wait"
	QUERY_WAIT_FALSE = "false"
)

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
