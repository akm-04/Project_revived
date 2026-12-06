package operator

import (
	"bytes"
	"context"
	"encoding/json"
	"time"

	d "gxb.local/backend/v2/internal/domain/adventure"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const (
	CodeAdventureUnknown  = "OPERATOR_ADVENTURE_UNKNOWN"
	CodeAdventureActive   = "OPERATOR_ADVENTURE_ACTIVE"
	CodeAdventureFavor    = "OPERATOR_ADVENTURE_FAVOR"
	CodeAdventureNoTarget = "OPERATOR_ADVENTURE_NO_TARGET"
)

// AdventureOccurrences is the adventure owner's occurrence store.
type AdventureOccurrences interface {
	ActiveTypesTx(context.Context, tx.Queryer, identity.PlayerID, time.Time) (map[int64]struct{}, error)
	InsertOccurrenceTx(context.Context, tx.Tx, d.Occurrence) (bool, error)
}

// AdventureWake emits the committed adventure notice (notices 33 and 34).
type AdventureWake interface {
	WakeAdventureNotice(context.Context, tx.Execer, identity.PlayerID) error
}

type adventureTriggerPayload struct {
	PlayerID    int64 `json:"player_id"`
	AdventureID int64 `json:"adventure_id"`
}

// AdventureTriggerHandler is M9 (debug): it forces one adventure event
// occurrence, bypassing the source trigger rate. Without adventure_id it picks
// the first idle event in source order. Favor needs a partner id the command
// does not carry, so it is refused.
func AdventureTriggerHandler(occurrences AdventureOccurrences, wake AdventureWake) Handler {
	return func(ctx context.Context, scope tx.Scope, command Command) (any, error) {
		if occurrences == nil || scope.Tx == nil {
			return nil, ErrUnavailable
		}
		var payload adventureTriggerPayload
		decoder := json.NewDecoder(bytes.NewReader(command.Payload))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&payload); err != nil {
			return nil, Refuse(CodePayloadInvalid, "the payload must be {player_id, adventure_id}", nil)
		}
		player := identity.PlayerID(payload.PlayerID)
		if !player.Valid() || payload.PlayerID/100000 <= 0 {
			return nil, Refuse(CodePayloadInvalid, "player_id must be a positive player id", nil)
		}
		at := scope.Operation.StartedAt.UTC()
		if at.IsZero() {
			return nil, ErrUnavailable
		}
		active, err := occurrences.ActiveTypesTx(ctx, scope.Tx, player, at)
		if err != nil {
			return nil, err
		}
		event, refusal := chooseAdventureEvent(payload.AdventureID, active)
		if refusal != nil {
			return nil, refusal
		}
		factKey := "operator-trigger:" + scope.Operation.ID.String()
		occurrence, err := d.NewOccurrence(factKey, player, event, at, 0)
		if err != nil {
			return nil, Refuse(CodePayloadInvalid, "the adventure event cannot produce an occurrence for this player", nil)
		}
		inserted, err := occurrences.InsertOccurrenceTx(ctx, scope.Tx, occurrence)
		if err != nil {
			return nil, err
		}
		if !inserted {
			return nil, Refuse(CodeAdventureActive, "an occurrence for this event already exists", nil)
		}
		if wake != nil {
			if err = wake.WakeAdventureNotice(ctx, scope.Tx, player); err != nil {
				return nil, err
			}
		}
		return occurrence, nil
	}
}

// chooseAdventureEvent resolves the requested id or the first idle source
// event. Favor is never auto-picked because it needs a partner.
func chooseAdventureEvent(requested int64, active map[int64]struct{}) (d.Event, *Refusal) {
	if requested != 0 {
		event, ok := d.Profile(requested)
		if !ok {
			return d.Event{}, Refuse(CodeAdventureUnknown, "adventure_id is not in the adventure catalogue", nil)
		}
		if event.ID == d.EventFavor {
			return d.Event{}, Refuse(CodeAdventureFavor, "the favor event needs a partner id and cannot be forced by this command", nil)
		}
		if _, busy := active[event.ID]; busy {
			return d.Event{}, Refuse(CodeAdventureActive, "that adventure event is already active for this player", nil)
		}
		return event, nil
	}
	for _, event := range d.Profiles() {
		if event.ID == d.EventFavor {
			continue
		}
		if _, busy := active[event.ID]; busy {
			continue
		}
		return event, nil
	}
	return d.Event{}, Refuse(CodeAdventureNoTarget, "every adventure event is already active for this player", nil)
}
