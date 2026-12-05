package events

import (
	"context"
	"errors"

	"gxb.local/backend/v2/internal/application/combat"
	dcombat "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
)

// errRequestBattleNotReady is the fail-loud answer for a battle that was never
// built at a request entry. There is no silent SERVER fallback: a caller that
// skipped NewRequestBattle is a defect, not an ineligible request.
var errRequestBattleNotReady = errors.New("events: client battle request decision is not ready")

// RequestBattle is one authenticated event request's client-battle decision.
// Build it once at the request entry; every resolve reuses it, and the typed
// deferral leaves the handler unchanged (CLIENT_BATTLE_ROUTE_V3 ruling 2).
type RequestBattle struct {
	decision combat.ClientBattleDecision
	ready    bool
}

// ClientBattleResolver is the single-attempt request path a battle resolves on.
type ClientBattleResolver interface {
	ResolveForClientBattle(context.Context, operation.Context, ids.UUID, combat.ClientBattleDecision) (combat.Resolved, error)
}

// ClientBattleBatchResolver is the wave request path a battle resolves on.
type ClientBattleBatchResolver interface {
	ClientBattleResolver
	ResolveBatchForClientBattle(context.Context, operation.Context, []ids.UUID, combat.ClientBattleDecision) ([]combat.Resolved, error)
}

// NewRequestBattle builds the decision for one authenticated stock request.
func NewRequestBattle(c context.Context, actor identity.ActorContext, mode dcombat.ModeKey) RequestBattle {
	return RequestBattle{decision: combat.RequestClientBattle(c, actor, mode), ready: true}
}

// Resolve resolves one attempt with the request's decision. The resolver error
// is returned unchanged so a typed deferral reaches the stockruntime edge.
func (battle RequestBattle) Resolve(c context.Context, port ClientBattleResolver, op operation.Context, attempt ids.UUID) (combat.Resolved, error) {
	if !battle.ready || port == nil {
		return combat.Resolved{}, errRequestBattleNotReady
	}
	return port.ResolveForClientBattle(c, op, attempt, battle.decision)
}

// ResolveBatch resolves a wave with the request's decision. The resolver error
// is returned unchanged so a typed deferral reaches the stockruntime edge.
func (battle RequestBattle) ResolveBatch(c context.Context, port ClientBattleBatchResolver, op operation.Context, attempts []ids.UUID) ([]combat.Resolved, error) {
	if !battle.ready || port == nil {
		return nil, errRequestBattleNotReady
	}
	return port.ResolveBatchForClientBattle(c, op, attempts, battle.decision)
}
