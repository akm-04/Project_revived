package events

import (
	"context"
	"testing"

	"gxb.local/backend/v2/internal/application/combat"
	dcombat "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
)

// recordingClientBattlePort records every call so the fail-loud tests can
// prove a bad battle never reaches the resolver.
type recordingClientBattlePort struct {
	resolveCalls int
	batchCalls   int
	decision     combat.ClientBattleDecision
	resolveErr   error
	batchErr     error
}

func (p *recordingClientBattlePort) ResolveForClientBattle(_ context.Context, _ operation.Context, _ ids.UUID, decision combat.ClientBattleDecision) (combat.Resolved, error) {
	p.resolveCalls++
	p.decision = decision
	return combat.Resolved{}, p.resolveErr
}

func (p *recordingClientBattlePort) ResolveBatchForClientBattle(_ context.Context, _ operation.Context, _ []ids.UUID, decision combat.ClientBattleDecision) ([]combat.Resolved, error) {
	p.batchCalls++
	p.decision = decision
	return nil, p.batchErr
}

func TestRequestBattleZeroValueFailsLoud(t *testing.T) {
	port := &recordingClientBattlePort{}
	if _, err := (RequestBattle{}).Resolve(context.Background(), port, operation.Context{}, ids.UUID{1}); err == nil {
		t.Fatal("zero-value Resolve returned no error")
	}
	if _, err := (RequestBattle{}).ResolveBatch(context.Background(), port, operation.Context{}, []ids.UUID{{1}}); err == nil {
		t.Fatal("zero-value ResolveBatch returned no error")
	}
	if port.resolveCalls != 0 || port.batchCalls != 0 {
		t.Fatalf("zero-value battle reached the port: resolve=%d batch=%d", port.resolveCalls, port.batchCalls)
	}
}

func TestRequestBattleNilPortFailsLoud(t *testing.T) {
	battle := NewRequestBattle(context.Background(), identity.ActorContext{}, dcombat.ModeLvbuTournament)
	if _, err := battle.Resolve(context.Background(), nil, operation.Context{}, ids.UUID{1}); err == nil {
		t.Fatal("nil-port Resolve returned no error")
	}
	if _, err := battle.ResolveBatch(context.Background(), nil, operation.Context{}, []ids.UUID{{1}}); err == nil {
		t.Fatal("nil-port ResolveBatch returned no error")
	}
}

func TestRequestBattleCarriesDecisionAndPreservesDeferral(t *testing.T) {
	deferred := &dcombat.ClientBattleRequiredError{Jobs: []dcombat.ClientJob{{AttemptID: ids.UUID{1}}}}
	port := &recordingClientBattlePort{resolveErr: deferred, batchErr: deferred}
	actor := identity.ActorContext{PlayerID: 7, LogicalServerID: 3}
	battle := NewRequestBattle(context.Background(), actor, dcombat.ModeZhugeEnemy)

	_, err := battle.Resolve(context.Background(), port, operation.Context{}, ids.UUID{1})
	if err != deferred {
		t.Fatalf("single deferral was changed: %v", err)
	}
	if !combat.IsClientBattleRequired(err) {
		t.Fatal("single deferral is not the typed client battle error")
	}
	if port.resolveCalls != 1 || port.decision.Mode != dcombat.ModeZhugeEnemy || port.decision.Actor.PlayerID != actor.PlayerID {
		t.Fatalf("single decision not carried: calls=%d decision=%+v", port.resolveCalls, port.decision)
	}

	_, err = battle.ResolveBatch(context.Background(), port, operation.Context{}, []ids.UUID{{1}, {2}})
	if err != deferred {
		t.Fatalf("batch deferral was changed: %v", err)
	}
	if !combat.IsClientBattleRequired(err) {
		t.Fatal("batch deferral is not the typed client battle error")
	}
	if port.batchCalls != 1 || port.decision.Mode != dcombat.ModeZhugeEnemy || port.decision.Actor.PlayerID != actor.PlayerID {
		t.Fatalf("batch decision not carried: calls=%d decision=%+v", port.batchCalls, port.decision)
	}
}
