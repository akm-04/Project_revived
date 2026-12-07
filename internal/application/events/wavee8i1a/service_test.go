package wavee8i1a

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee8i1a"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type fakeTransaction struct{}

func (fakeTransaction) QueryRow(context.Context, string, ...any) tx.Row { return nil }
func (fakeTransaction) Exec(context.Context, string, ...any) (tx.CommandTag, error) {
	return nil, nil
}
func (fakeTransaction) Commit(context.Context) error   { return nil }
func (fakeTransaction) Rollback(context.Context) error { return nil }

type fakeOccurrences struct{ occurrence *events.Occurrence }

func (f fakeOccurrences) ClaimOccurrenceTx(context.Context, tx.Queryer, int64, int64, time.Time) (*events.Occurrence, error) {
	return f.occurrence, nil
}

type fakeCharges struct{ total int64 }

func (f fakeCharges) PlayerChargeTx(context.Context, tx.Queryer, identity.PlayerID, time.Time, time.Time) (int64, error) {
	return f.total, nil
}
func (fakeCharges) ServerChargeTx(context.Context, tx.Queryer, identity.LogicalServerID, time.Time, time.Time) (int64, error) {
	return 0, nil
}
func (fakeCharges) PlayerChargedTx(context.Context, tx.Queryer, identity.PlayerID, time.Time, time.Time) (bool, error) {
	return false, nil
}
func (fakeCharges) LifetimeChargeTx(context.Context, tx.Queryer, identity.PlayerID) (int64, bool, error) {
	return 0, false, nil
}

type fakeClaimStore struct {
	rows   map[string]appevents.Claim
	grants int64
}

func claimKey(claim appevents.Claim) string {
	return fmt.Sprintf("%d/%d/%d/%s", claim.PlayerID, claim.OccurrenceID, claim.Tier, claim.Period)
}

func (f *fakeClaimStore) ClaimTx(_ context.Context, _ tx.Queryer, playerID, occurrenceID, tier int64, period string) (*appevents.Claim, error) {
	claim, found := f.rows[claimKey(appevents.Claim{PlayerID: playerID, OccurrenceID: occurrenceID, Tier: tier, Period: period})]
	if !found {
		return nil, nil
	}
	return &claim, nil
}

func (f *fakeClaimStore) InsertClaimTx(_ context.Context, _ tx.Tx, claim appevents.Claim) (appevents.Claim, bool, error) {
	if stored, found := f.rows[claimKey(claim)]; found {
		return stored, false, nil
	}
	f.rows[claimKey(claim)] = claim
	return claim, true, nil
}

func (f *fakeClaimStore) UpdateClaimReplyTx(_ context.Context, _ tx.Tx, claim appevents.Claim, body json.RawMessage) error {
	claim.AwardBody = append(json.RawMessage(nil), body...)
	f.rows[claimKey(claim)] = claim
	return nil
}

type fakeGrants struct{ granted []int64 }

func (f *fakeGrants) SettleGrantTx(_ context.Context, _ tx.Tx, _ identity.ActorContext, plan grant.Plan, _ operation.Context, _ appi5.GrantTxOptions) (appi5.GrantResult, error) {
	for _, line := range plan.Lines {
		f.granted = append(f.granted, line.Amount)
	}
	return appi5.GrantResult{}, nil
}

func TestSettleChargeRebateGrantsOnlyTheCumulativeDifference(t *testing.T) {
	at := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	occurrence := &events.Occurrence{ID: 77, LogicalServerID: 3, ActivityID: d.GoddessBlessingActivityID, StartsAt: at.Add(-24 * time.Hour)}
	claims := &fakeClaimStore{rows: map[string]appevents.Claim{}}
	grants := &fakeGrants{}
	charges := fakeCharges{total: 5000}
	child := Child{
		ActivityID:   d.GoddessBlessingActivityID,
		Entitlements: appevents.Entitlements{Claims: claims, Grant: appevents.ChoiceGrant{Grants: grants}},
		Charges:      charges,
		Occurrences:  fakeOccurrences{occurrence: occurrence},
	}
	actor := identity.ActorContext{PlayerID: 7, LogicalServerID: 3}

	if err := child.SettleChargeRebateTx(context.Background(), fakeTransaction{}, actor, operation.Context{}, "rev", at, 5000); err != nil {
		t.Fatal(err)
	}
	if len(grants.granted) != 1 || grants.granted[0] != 5000 {
		t.Fatalf("first rebate grants = %v", grants.granted)
	}

	child.Charges = fakeCharges{total: 8000}
	if err := child.SettleChargeRebateTx(context.Background(), fakeTransaction{}, actor, operation.Context{}, "rev", at, 3000); err != nil {
		t.Fatal(err)
	}
	if len(grants.granted) != 2 || grants.granted[1] != 3000 {
		t.Fatalf("second rebate grants = %v", grants.granted)
	}

	if err := child.SettleChargeRebateTx(context.Background(), fakeTransaction{}, actor, operation.Context{}, "rev", at, 1000); err != nil {
		t.Fatal(err)
	}
	if len(grants.granted) != 2 {
		t.Fatalf("an unchanged cumulative total granted again: %v", grants.granted)
	}
	claim, found := claims.rows[claimKey(appevents.Claim{PlayerID: 7, OccurrenceID: 77, Tier: d.GoddessRebateRowID, Period: appevents.PermanentPeriod()})]
	if !found {
		t.Fatal("rebate claim row missing")
	}
	var body goddessRebateBody
	if err := json.Unmarshal(claim.AwardBody, &body); err != nil {
		t.Fatal(err)
	}
	if body.Granted != 8000 {
		t.Fatalf("stored cumulative rebate = %d", body.Granted)
	}
}

func TestSettleChargeRebateSkipsOutsideAnOccurrence(t *testing.T) {
	claims := &fakeClaimStore{rows: map[string]appevents.Claim{}}
	grants := &fakeGrants{}
	child := Child{
		ActivityID:   d.GoddessBlessingActivityID,
		Entitlements: appevents.Entitlements{Claims: claims, Grant: appevents.ChoiceGrant{Grants: grants}},
		Charges:      fakeCharges{total: 5000},
		Occurrences:  fakeOccurrences{},
	}
	actor := identity.ActorContext{PlayerID: 7, LogicalServerID: 3}
	if err := child.SettleChargeRebateTx(context.Background(), fakeTransaction{}, actor, operation.Context{}, "rev", time.Now().UTC(), 5000); err != nil {
		t.Fatal(err)
	}
	if len(grants.granted) != 0 || len(claims.rows) != 0 {
		t.Fatalf("charge without an occurrence granted %v, rows %d", grants.granted, len(claims.rows))
	}
	if err := (Child{ActivityID: d.ServerChargeActivityID}).SettleChargeRebateTx(context.Background(), fakeTransaction{}, actor, operation.Context{}, "rev", time.Now().UTC(), 5000); err != nil {
		t.Fatal(err)
	}
	if len(grants.granted) != 0 {
		t.Fatalf("another window granted %v", grants.granted)
	}
}
