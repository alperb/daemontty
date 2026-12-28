package store

import (
	"context"
	"encoding/json"
	"math"
	"time"

	"github.com/alperb/daemontty/internal/store/db"
)

const (
	COUNT_AUDIT_LISTED_DEFAULT = 100
	COUNT_AUDIT_LISTED_MAXIMUM = 500
)

// Append-only: the store offers no way to change or delete an event (ADR 0033).
// Detail must never carry secret values; callers log key names, not values.
type AuditEvent struct {
	ID         int64          `json:"id"`
	CreatedAt  time.Time      `json:"created_at"`
	ActorKind  string         `json:"actor_kind"`
	ActorID    *int64         `json:"actor_id,omitempty"`
	ActorLabel string         `json:"actor_label,omitempty"`
	ClientIP   string         `json:"client_ip,omitempty"`
	Action     string         `json:"action"`
	AppID      *int64         `json:"-"`
	AppName    string         `json:"app,omitempty"`
	Target     string         `json:"target,omitempty"`
	Outcome    string         `json:"outcome"`
	Detail     map[string]any `json:"detail,omitempty"`
}

type AuditFilter struct {
	ActorKind string
	AppName   string
	Action    string
	// Paging cursor: only events with a smaller id; 0 means from the newest.
	BeforeID int64
	Limit    int
}

func (s *Store) RecordAudit(ctx context.Context, e AuditEvent) error {
	var detail []byte
	if len(e.Detail) > 0 {
		var err error
		if detail, err = json.Marshal(e.Detail); err != nil {
			return err
		}
	}
	return s.q.InsertAuditEvent(ctx, db.InsertAuditEventParams{
		CreatedAt: s.unix(), ActorKind: e.ActorKind, ActorID: nullInt(e.ActorID), ActorLabel: e.ActorLabel,
		ClientIp: e.ClientIP, Action: e.Action, AppID: nullInt(e.AppID), AppName: e.AppName,
		Target: e.Target, Outcome: e.Outcome, Detail: string(detail),
	})
}

func (s *Store) ListAudit(ctx context.Context, f AuditFilter) ([]AuditEvent, error) {
	before := f.BeforeID
	if before <= 0 {
		before = math.MaxInt64
	}
	limit := f.Limit
	if limit <= 0 {
		limit = COUNT_AUDIT_LISTED_DEFAULT
	}
	limit = min(limit, COUNT_AUDIT_LISTED_MAXIMUM)
	rows, err := s.q.ListAuditEvents(ctx, db.ListAuditEventsParams{
		BeforeID: before, ActorKind: f.ActorKind, AppName: f.AppName, Action: f.Action, MaxRows: int64(limit),
	})
	if err != nil {
		return nil, err
	}
	out := make([]AuditEvent, 0, len(rows))
	for _, r := range rows {
		e := AuditEvent{
			ID: r.ID, CreatedAt: timeOf(r.CreatedAt), ActorKind: r.ActorKind, ActorID: intPtr(r.ActorID),
			ActorLabel: r.ActorLabel, ClientIP: r.ClientIp, Action: r.Action, AppID: intPtr(r.AppID),
			AppName: r.AppName, Target: r.Target, Outcome: r.Outcome,
		}
		if r.Detail != "" {
			if err := json.Unmarshal([]byte(r.Detail), &e.Detail); err != nil {
				return nil, err
			}
		}
		out = append(out, e)
	}
	return out, nil
}
