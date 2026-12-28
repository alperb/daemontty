package api

import (
	"strconv"

	"github.com/alperb/daemontty/internal/store"
	"github.com/gofiber/fiber/v3"
)

const (
	KEY_LOCAL_ADMIN = "admin"

	ACTOR_ADMIN     = "admin"
	ACTOR_TOKEN     = "token"
	ACTOR_ANONYMOUS = "anonymous"

	OUTCOME_OK     = "ok"
	OUTCOME_DENIED = "denied"
	OUTCOME_FAILED = "failed"

	ACTION_LOGIN          = "session.login"
	ACTION_LOGOUT         = "session.logout"
	ACTION_APP_CREATE     = "app.create"
	ACTION_APP_UPDATE     = "app.update"
	ACTION_APP_DELETE     = "app.delete"
	ACTION_APP_RESTART    = "app.restart"
	ACTION_ENV_REPLACE    = "env.replace"
	ACTION_REGISTRY_SET   = "registry.set"
	ACTION_REGISTRY_CLEAR = "registry.clear"
	ACTION_TOKEN_CREATE   = "token.create"
	ACTION_TOKEN_REVOKE   = "token.revoke"
	ACTION_TOKEN_REJECTED = "token.rejected"
	ACTION_DEPLOY_START   = "deploy.start"
	ACTION_ROLLBACK_START = "rollback.start"

	QUERY_AUDIT_ACTOR  = "actor"
	QUERY_AUDIT_APP    = "app"
	QUERY_AUDIT_ACTION = "action"
	QUERY_AUDIT_BEFORE = "before"
	QUERY_AUDIT_LIMIT  = "limit"
)

// A failed write is logged, not returned: the action already happened, and
// refusing to answer would not undo it (ADR 0033).
func (s *Server) audit(c fiber.Ctx, action, outcome string, app *store.App, target string, detail map[string]any) {
	e := s.auditBase(c, app)
	e.Action, e.Outcome, e.Target, e.Detail = action, outcome, target, detail
	if err := s.Store.RecordAudit(c.Context(), e); err != nil {
		s.Log.Error("record audit event", "action", action, "err", err)
	}
}

// Who is acting and from where, taken from the request.
func (s *Server) auditBase(c fiber.Ctx, app *store.App) store.AuditEvent {
	e := store.AuditEvent{ActorKind: ACTOR_ANONYMOUS, ClientIP: clientIP(c)}
	if tok, ok := c.Locals(KEY_LOCAL_TOKEN).(store.Token); ok {
		e.ActorKind, e.ActorID, e.ActorLabel = ACTOR_TOKEN, &tok.ID, tok.Name
	} else if admin, _ := c.Locals(KEY_LOCAL_ADMIN).(bool); admin {
		e.ActorKind, e.ActorLabel = ACTOR_ADMIN, ACTOR_ADMIN
	}
	if app != nil {
		e.AppID, e.AppName = &app.ID, app.Name
	}
	return e
}

func id(n int64) string { return strconv.FormatInt(n, 10) }

func (s *Server) listAudit(c fiber.Ctx) error {
	before, _ := strconv.ParseInt(c.Query(QUERY_AUDIT_BEFORE), 10, 64)
	limit, _ := strconv.Atoi(c.Query(QUERY_AUDIT_LIMIT))
	events, err := s.Store.ListAudit(c.Context(), store.AuditFilter{
		ActorKind: c.Query(QUERY_AUDIT_ACTOR), AppName: c.Query(QUERY_AUDIT_APP), Action: c.Query(QUERY_AUDIT_ACTION),
		BeforeID: before, Limit: limit,
	})
	if err != nil {
		return err
	}
	resp := fiber.Map{"events": events}
	if n := len(events); n > 0 {
		resp["next_before"] = events[n-1].ID
	}
	return c.JSON(resp)
}
