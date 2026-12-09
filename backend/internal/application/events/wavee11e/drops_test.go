package wavee11e

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee11e"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/modes"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/payload"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type dropTx struct{}

func (dropTx) QueryRow(context.Context, string, ...any) tx.Row { return nil }
func (dropTx) Exec(context.Context, string, ...any) (tx.CommandTag, error) {
	return nil, nil
}
func (dropTx) Commit(context.Context) error   { return nil }
func (dropTx) Rollback(context.Context) error { return nil }

type dropOccurrences struct{ occurrence *events.Occurrence }

func (o dropOccurrences) ActiveOccurrenceTx(context.Context, tx.Queryer, int64, int64, time.Time) (*events.Occurrence, error) {
	return o.occurrence, nil
}

type dropClaims struct {
	rows map[[3]int64]appevents.Claim
}

func (c *dropClaims) ClaimTx(_ context.Context, _ tx.Queryer, playerID, occurrenceID, tier int64, period string) (*appevents.Claim, error) {
	claim, found := c.rows[[3]int64{playerID, occurrenceID, tier}]
	if !found || claim.Period != period {
		return nil, nil
	}
	return &claim, nil
}

func (c *dropClaims) InsertClaimTx(_ context.Context, _ tx.Tx, claim appevents.Claim) (appevents.Claim, bool, error) {
	key := [3]int64{claim.PlayerID, claim.OccurrenceID, claim.Tier}
	if _, found := c.rows[key]; found {
		return appevents.Claim{}, false, nil
	}
	c.rows[key] = claim
	return claim, true, nil
}

func (c *dropClaims) UpdateClaimReplyTx(_ context.Context, _ tx.Tx, claim appevents.Claim, body json.RawMessage) error {
	claim.AwardBody = body
	c.rows[[3]int64{claim.PlayerID, claim.OccurrenceID, claim.Tier}] = claim
	return nil
}

func (c *dropClaims) PlayerPeriodClaimCountsTx(context.Context, tx.Queryer, int64, int64, string, int) (map[int64]int64, error) {
	return nil, nil
}

func (c *dropClaims) PlayerPeriodClaimsWithBodiesTx(context.Context, tx.Queryer, int64, int64, string, int) ([]appevents.Claim, error) {
	return nil, nil
}

func dropFixture(at time.Time, state stickState) (*StickBless, *dropClaims, operation.Context) {
	claims := &dropClaims{rows: map[[3]int64]appevents.Claim{}}
	if state != (stickState{}) {
		body, version, _ := payload.Encode(state)
		claims.rows[[3]int64{55, 9, stickStateTier}] = appevents.Claim{
			PlayerID: 55, OccurrenceID: 9, Tier: stickStateTier, Period: stickStatePeriod,
			Choice: 1, AwardBody: body, PayloadVersion: version,
		}
	}
	stick := &StickBless{
		ActivityID: d.ActivityStickBlessID, Claims: claims,
		Events: dropOccurrences{occurrence: &events.Occurrence{ID: 9, ActivityID: d.ActivityStickBlessID, LogicalServerID: 1}},
	}
	return stick, claims, operation.Context{StartedAt: at, EntropySeed: [32]byte{7}}
}

func dropActor() identity.ActorContext {
	return identity.ActorContext{PlayerID: 55, LogicalServerID: 1}
}

func TestCampaignStickDropGrantsAndCaps(t *testing.T) {
	at := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	stick, _, op := dropFixture(at, stickState{})
	item, count, err := stick.CampaignStickDropTx(context.Background(), dropTx{}, dropActor(), d.DropGachaBox, 3, op, at)
	if err != nil || item != d.StickItemID || count != 3 {
		t.Fatalf("campaign drop = %d x%d %v", item, count, err)
	}

	capped, _, op2 := dropFixture(at, stickState{CampaignDropDay: modes.Day(at), CampaignDropCount: d.CampaignDropDailyLimit - 1})
	_, count, err = capped.CampaignStickDropTx(context.Background(), dropTx{}, dropActor(), d.DropGachaBox, 5, op2, at)
	if err != nil || count != 1 {
		t.Fatalf("campaign drop at the cap = %d %v, want 1", count, err)
	}
}

func TestSummonStickDropCapsAtTheWeeklyLimit(t *testing.T) {
	at := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	stick, _, op := dropFixture(at, stickState{SummonDropWeek: modes.WeekStart(at), SummonDropCount: d.SummonDropWeeklyLimit})
	_, count, err := stick.SummonStickDropTx(context.Background(), dropTx{}, dropActor(), d.DropGachaBox, 1, op, at)
	if err != nil || count != 0 {
		t.Fatalf("summon drop at the weekly cap = %d %v, want 0", count, err)
	}
}

func TestCampaignStickDropStopsWhenTheOccurrenceEnded(t *testing.T) {
	at := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	ended := at.Add(-time.Minute)
	stick, _, op := dropFixture(at, stickState{})
	stick.Events = dropOccurrences{occurrence: &events.Occurrence{ID: 9, ActivityID: d.ActivityStickBlessID, LogicalServerID: 1, EndsAt: &ended}}
	item, count, err := stick.CampaignStickDropTx(context.Background(), dropTx{}, dropActor(), d.DropGachaBox, 3, op, at)
	if err != nil || item != 0 || count != 0 {
		t.Fatalf("drop after the occurrence ended = %d x%d %v, want nothing", item, count, err)
	}
}

func TestStickStateResetsDropsOnDayAndWeek(t *testing.T) {
	day, week := modes.Day(time.Now()), modes.WeekStart(time.Now())
	state := normalizeStickState(stickState{CampaignDropDay: day - 1, CampaignDropCount: 4, SummonDropWeek: week - 7, SummonDropCount: 9}, day, week)
	if state.CampaignDropCount != 0 || state.SummonDropCount != 0 || state.CampaignDropDay != day || state.SummonDropWeek != week {
		t.Fatalf("drop reset = %#v", state)
	}
	same := normalizeStickState(stickState{CampaignDropDay: day, CampaignDropCount: 4, SummonDropWeek: week, SummonDropCount: 9}, day, week)
	if same.CampaignDropCount != 4 || same.SummonDropCount != 9 {
		t.Fatalf("same day/week reset = %#v", same)
	}
	if base := stickBaseInfo(same); base["campaign_drop_count"] != int64(4) || base["summon_drop_count"] != int64(9) {
		t.Fatalf("base info = %#v", base)
	}
}
