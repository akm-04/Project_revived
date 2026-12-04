package events

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"gxb.local/backend/v2/internal/domain/events"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// ErrHookKindUnregistered fails a hook read closed: an unregistered kind is a
// wiring error, never an empty active set.
var ErrHookKindUnregistered = errors.New("events: hook kind is not registered")

// ActiveHookReader is the read-only store seam (eventstore.Store satisfies it).
type ActiveHookReader interface {
	ActiveHooksTx(context.Context, tx.Queryer, int64, time.Time, string) ([]json.RawMessage, error)
}

// ActiveHookTx reports the hooks of one registered kind that are RUNNING on
// the logical server at at. It never writes, never locks and never returns a
// CLAIM_WINDOW hook (I11A_EVENTS_SHARED_SEAMS_V1 S4).
func (registry HookRegistry) ActiveHookTx(ctx context.Context, reader ActiveHookReader, q tx.Queryer, logicalServerID int64, hookKind string, at time.Time) ([]events.Hook, error) {
	if ctx == nil || reader == nil || q == nil || logicalServerID <= 0 || strings.TrimSpace(hookKind) == "" || at.IsZero() {
		return nil, ErrUnavailable
	}
	if !registry.Registered(hookKind) {
		return nil, ErrHookKindUnregistered
	}
	raw, err := reader.ActiveHooksTx(ctx, q, logicalServerID, at.UTC(), hookKind)
	if err != nil {
		return nil, err
	}
	hooks := make([]events.Hook, 0, len(raw))
	for _, payload := range raw {
		var hook events.Hook
		if err := json.Unmarshal(payload, &hook); err != nil {
			return nil, err
		}
		if hook.Kind != hookKind {
			return nil, fmt.Errorf("events: decoded hook kind %q does not match %q", hook.Kind, hookKind)
		}
		hooks = append(hooks, hook)
	}
	return hooks, nil
}

// HookQuery binds the registered kinds to their read-only store seam so callers
// do not pass the reader on every read.
type HookQuery struct {
	Registry HookRegistry
	Reader   ActiveHookReader
}

func (query HookQuery) ActiveHookTx(ctx context.Context, q tx.Queryer, logicalServerID int64, hookKind string, at time.Time) ([]events.Hook, error) {
	return query.Registry.ActiveHookTx(ctx, query.Reader, q, logicalServerID, hookKind, at)
}
