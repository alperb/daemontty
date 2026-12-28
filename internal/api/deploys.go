package api

import (
	"errors"
	"fmt"
	"maps"
	"slices"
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

func requestFor(c fiber.Ctx) deploy.Request {
	req := deploy.Request{Trigger: TRIGGER_ADMIN}
	if tok, ok := c.Locals(KEY_LOCAL_TOKEN).(store.Token); ok {
		req.Trigger, req.TokenID = TRIGGER_API, &tok.ID
	}
	return req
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
	req := requestFor(c)
	req.Image, req.Env = image, body.Env
	dep, done, err := s.Deployer.Start(c.Context(), a, req)
	if err != nil {
		return err
	}
	s.Log.Info("deploy started", "app", a.Name, "deploy", dep.ID, "image", image, "trigger", req.Trigger)
	s.audit(c, ACTION_DEPLOY_START, OUTCOME_OK, &a, id(dep.ID), map[string]any{"image": image, "env_override_keys": slices.Sorted(maps.Keys(body.Env))})
	return respondDeploy(c, a, dep, done)
}

// The body is optional: without deploy_id the app goes back to whatever was
// live before the current deploy.
func (s *Server) rollback(c fiber.Ctx) error {
	var body struct {
		DeployID *int64 `json:"deploy_id"`
	}
	if len(c.Body()) > 0 {
		if err := decodeJSON(c, &body); err != nil {
			return err
		}
	}
	a := appOf(c)
	req := requestFor(c)
	dep, done, err := s.Deployer.StartRollback(c.Context(), a, body.DeployID, req)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return fiber.NewError(fiber.StatusNotFound, "deploy not found")
	case errors.Is(err, deploy.ErrNoRollbackTarget), errors.Is(err, deploy.ErrNotRollbackable), errors.Is(err, deploy.ErrAlreadyLive):
		return fiber.NewError(fiber.StatusConflict, err.Error())
	case err != nil:
		return err
	}
	s.Log.Info("rollback started", "app", a.Name, "deploy", dep.ID, "rollback_of", *dep.RollbackOf, "trigger", req.Trigger)
	s.audit(c, ACTION_ROLLBACK_START, OUTCOME_OK, &a, id(dep.ID), map[string]any{"rollback_of": *dep.RollbackOf, "image": dep.Image})
	return respondDeploy(c, a, dep, done)
}

// Shared by deploy and rollback so both keep the ADR 0021 contract:
// 200 live, 422 failed with the old version still serving, 202 with ?wait=false.
func respondDeploy(c fiber.Ctx, a store.App, dep store.Deploy, done <-chan store.Deploy) error {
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
