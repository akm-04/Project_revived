package zhuge

import (
	"context"
	"strings"
	"testing"
	"time"

	ca "gxb.local/backend/v2/internal/application/characterasset"
	combat "gxb.local/backend/v2/internal/application/combat"
	gen "gxb.local/backend/v2/internal/application/generation"
	cd "gxb.local/backend/v2/internal/domain/combat"
	d "gxb.local/backend/v2/internal/domain/events/zhuge"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/policy"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// TestStartChoiceConformanceZhugeEnemy STARTs 2198 type 7 twice for one maze
// point with two different teams. ModeZhugeEnemy is ServerReport with the
// REPLAYS_FROZEN rule: the stage fingerprint excludes the team, so the second
// START must freeze the same fingerprint (START_REPLAY_GUARD_V1).
func TestStartChoiceConformanceZhugeEnemy(t *testing.T) {
	at := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	policies, err := policy.NewSet(policy.Ref{Name: "content", Version: strings.Repeat("a", 64)})
	if err != nil {
		t.Fatal(err)
	}
	timed, err := gen.NewTimedOperation(operation.Context{ID: ids.UUID{1}, StartedAt: at, Policies: policies}, at)
	if err != nil {
		t.Fatal(err)
	}
	scope := gen.TimedScope{Operation: timed, Attempt: 1, Options: tx.Options{Isolation: tx.Serializable}}
	fake := &startChoiceCombat{}
	service := Service{Combat: fake}
	actor := identity.ActorContext{PlayerID: 7, LogicalServerID: 1}
	stage := d.BattleStage{OccurrenceID: 9, PlayerID: 7, Index: 3, EventID: 13010, DialogID: 13011, FightID: 95301001}
	stars := map[int64]int64{10001001: 3, 10001002: 4}
	first, err := service.battleStartRequest(scope, actor, stage, d.BattleSelection{FightID: stage.FightID,
		Heroes: []d.MemberInfo{{TableID: 10001001, InitID: 10001001}}}, stars)
	if err != nil {
		t.Fatalf("first START: %v", err)
	}
	second, err := service.battleStartRequest(scope, actor, stage, d.BattleSelection{FightID: stage.FightID,
		Heroes: []d.MemberInfo{{TableID: 10001002, InitID: 10001002}}}, stars)
	if err != nil {
		t.Fatalf("second START: %v", err)
	}
	if first.Mode != cd.ModeZhugeEnemy || second.Mode != cd.ModeZhugeEnemy {
		t.Fatalf("modes %q and %q", first.Mode, second.Mode)
	}
	if first.Locator != second.Locator || first.GenerationRef != second.GenerationRef {
		t.Fatalf("the two STARTs name different stages: %+v / %+v", first.Locator, second.Locator)
	}
	if first.StartFingerprint != second.StartFingerprint {
		t.Fatal("a changed team changed the frozen stage fingerprint")
	}
	if first.Battle.Context == nil || first.Battle.Context.Transform != d.BattleTransform {
		t.Fatalf("battle context %+v", first.Battle.Context)
	}
	if first.Battle.CampaignType != d.BattleCampaignType || first.Battle.BattleID != stage.FightID {
		t.Fatalf("battle %d/%d", first.Battle.CampaignType, first.Battle.BattleID)
	}
	if fake.waves != 2 {
		t.Fatalf("MonsterWaves calls = %d", fake.waves)
	}
}

// startChoiceCombat answers the CombatPort reads the zhuge START builder makes.
type startChoiceCombat struct {
	waves int
}

func (c *startChoiceCombat) MonsterWaves(fightID int64) ([][]combat.Participant, error) {
	c.waves++
	return [][]combat.Participant{{{Origin: cd.Template, Kind: cd.HeroActor, Identity: 94501001,
		TemplateParams: map[string]any{"player_id": int64(0), "partner_id": int64(94501001), "table_id": int64(94501001), "star": int64(1), "lev": int64(1), "color": int64(1)}}}}, nil
}

func (c *startChoiceCombat) StartTx(context.Context, tx.Tx, ca.CoherentReadScope, combat.StartRequest) (combat.Started, error) {
	return combat.Started{}, nil
}

func (c *startChoiceCombat) Resolve(context.Context, operation.Context, ids.UUID) (combat.Resolved, error) {
	return combat.Resolved{}, nil
}

func (c *startChoiceCombat) ResolveForClientBattle(context.Context, operation.Context, ids.UUID, combat.ClientBattleDecision) (combat.Resolved, error) {
	return combat.Resolved{}, nil
}

func (c *startChoiceCombat) TerminalTx(context.Context, tx.Tx, combat.TerminalRequest) (combat.Settled, error) {
	return combat.Settled{}, nil
}
