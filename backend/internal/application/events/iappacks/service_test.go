package iappacks

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/iappacks"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	dp "gxb.local/backend/v2/internal/domain/privilege"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type fakeQueryer struct{ tx.Tx }

type fakeOccurrences struct {
	occurrence *events.Occurrence
	err        error
	activityID int64
}

func (o *fakeOccurrences) ActiveOccurrenceTx(_ context.Context, _ tx.Queryer, _ int64, activityID int64, _ time.Time) (*events.Occurrence, error) {
	o.activityID = activityID
	return o.occurrence, o.err
}

type fakeCharges struct {
	counts   map[int64]int64
	from, to time.Time
	ids      []int64
	err      error
}

func (c *fakeCharges) PlayerProductCountsTx(_ context.Context, _ tx.Queryer, _ identity.PlayerID, from, to time.Time, chargeIDs []int64) (map[int64]int64, error) {
	c.from, c.to, c.ids = from, to, chargeIDs
	return c.counts, c.err
}

func (c *fakeCharges) PlayerProductLastBuysTx(_ context.Context, _ tx.Queryer, _ identity.PlayerID, _ []int64) (map[int64]int64, error) {
	return nil, c.err
}

type fakeClaims struct {
	counts map[int64]map[int64]int64
}

func (f *fakeClaims) ClaimCountsByAwardTx(_ context.Context, _ tx.Queryer, _ int64, occurrenceID int64) (map[int64]int64, error) {
	return f.counts[occurrenceID], nil
}

func (f *fakeClaims) InsertClaimTx(_ context.Context, _ tx.Tx, claim appevents.Claim) (appevents.Claim, bool, error) {
	if f.counts == nil {
		f.counts = make(map[int64]map[int64]int64)
	}
	byAward := f.counts[claim.OccurrenceID]
	if byAward == nil {
		byAward = make(map[int64]int64)
		f.counts[claim.OccurrenceID] = byAward
	}
	byAward[claim.Tier]++
	return claim, true, nil
}

type fakeDefinitions struct {
	record *appevents.DefinitionRecord
	err    error
}

func (d *fakeDefinitions) DefinitionTx(context.Context, tx.Queryer, int64, int64) (*appevents.DefinitionRecord, error) {
	return d.record, d.err
}

type fakeGifts struct {
	lines    []events.RewardLine
	found    bool
	giftID   int64
	revision string
}

func (g *fakeGifts) GiftTxAtRevision(_ context.Context, _ tx.Queryer, revision string, giftID int64) ([]events.RewardLine, bool, error) {
	g.revision, g.giftID = revision, giftID
	return g.lines, g.found, nil
}

func testOccurrence(activityID int64, starts time.Time) events.Occurrence {
	ends := starts.Add(7 * 24 * time.Hour)
	return events.Occurrence{ID: 9, LogicalServerID: 3, ActivityID: activityID, DefinitionRevision: 1, StartsAt: starts, EndsAt: &ends}
}

func TestDetailsSingleAndRows(t *testing.T) {
	starts := time.Date(2026, 12, 5, 5, 0, 0, 0, time.UTC)
	at := starts.Add(time.Hour)
	occurrence := testOccurrence(d.TimeLimit1115ActivityID, starts)
	charges := &fakeCharges{counts: map[int64]int64{}}
	child := Child{ActivityID: d.TimeLimit1115ActivityID, Resolver: Resolver{Occurrences: &fakeOccurrences{}, Charges: charges, Claims: &fakeClaims{}, Gifts: &fakeGifts{}, Definitions: testDefinitions("rev")}}
	details, err := child.DetailsTx(context.Background(), fakeQueryer{}, identity.PlayerID(7), occurrence, at)
	if err != nil || !reflect.DeepEqual(details, map[string]any{"is_can_buy": int64(1)}) {
		t.Fatalf("details = %#v err = %v", details, err)
	}

	charges.counts = map[int64]int64{80005004: 2}
	child.ActivityID = d.MonthLimit1150ActivityID
	occurrence = testOccurrence(d.MonthLimit1150ActivityID, starts)
	details, err = child.DetailsTx(context.Background(), fakeQueryer{}, identity.PlayerID(7), occurrence, at)
	base, ok := details["base_info"].(map[string]any)
	if err != nil || !ok || !reflect.DeepEqual(base["award_ids"], []int64{80005001, 80005002, 80005003, 80005004}) || !reflect.DeepEqual(base["buy_times"], []int64{0, 0, 0, 2}) {
		t.Fatalf("1150 details = %#v err = %v", details, err)
	}
	if !charges.from.Equal(starts) || !charges.to.Equal(at) || len(charges.ids) != 4 {
		t.Fatalf("count window = %v..%v ids %v", charges.from, charges.to, charges.ids)
	}
}

// TestDetailsReadsTheOccurrencePurchase covers 1233: its gift carries no
// crystal, so the charge ledger stays empty and the occurrence-keyed claim row
// is the record of the purchase.
func TestDetailsReadsTheOccurrencePurchase(t *testing.T) {
	starts := time.Date(2026, 12, 5, 5, 0, 0, 0, time.UTC)
	at := starts.Add(time.Hour)
	occurrence := testOccurrence(d.Select1233ActivityID, starts)
	charges := &fakeCharges{counts: map[int64]int64{}}
	claims := &fakeClaims{counts: map[int64]map[int64]int64{occurrence.ID: {81006002: 1}}}
	child := Child{ActivityID: d.Select1233ActivityID, Resolver: Resolver{Occurrences: &fakeOccurrences{}, Charges: charges, Claims: claims, Gifts: &fakeGifts{}, Definitions: testDefinitions("rev")}}
	details, err := child.DetailsTx(context.Background(), fakeQueryer{}, identity.PlayerID(7), occurrence, at)
	if err != nil || details["buy_id"] != int64(81006002) {
		t.Fatalf("1233 details = %#v err = %v", details, err)
	}
}

type resolverCase struct {
	name    string
	counts  map[int64]int64
	lines   []events.RewardLine
	found   bool
	wantErr error
}

func TestResolveEventPackTx(t *testing.T) {
	starts := time.Date(2026, 12, 5, 5, 0, 0, 0, time.UTC)
	at := starts.Add(time.Hour)
	cases := []resolverCase{
		{
			name:  "strips the gift crystal into the product line",
			lines: []events.RewardLine{{Kind: events.RewardKindCurrency, ResourceKey: "crystal", Amount: 500}, {Kind: events.RewardKindItem, ItemID: 50001517, Amount: 1}},
			found: true,
		},
		{
			name:    "sold out",
			counts:  map[int64]int64{80003001: 1},
			lines:   []events.RewardLine{{Kind: events.RewardKindCurrency, ResourceKey: "crystal", Amount: 500}},
			found:   true,
			wantErr: dp.ErrChargeRefused,
		},
		{
			name:    "gift not shipped at the revision",
			lines:   nil,
			found:   false,
			wantErr: appevents.ErrCatalogueMissing,
		},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if test.counts == nil {
				test.counts = map[int64]int64{}
			}
			gifts := &fakeGifts{lines: test.lines, found: test.found}
			child := Child{ActivityID: d.TimeLimit1115ActivityID, Resolver: Resolver{Occurrences: &fakeOccurrences{occurrence: occurrencePtr(testOccurrence(d.TimeLimit1115ActivityID, starts))}, Charges: &fakeCharges{counts: test.counts}, Claims: &fakeClaims{}, Gifts: gifts, Definitions: testDefinitions("rev")}}
			a := identity.ActorContext{PlayerID: identity.PlayerID(7), LogicalServerID: identity.LogicalServerID(3)}
			product, lines, err := child.ResolveEventPackTx(context.Background(), fakeQueryer{}, a, 80003001, "rev", at, operation.Context{})
			if !errors.Is(err, test.wantErr) {
				t.Fatalf("err = %v, want %v", err, test.wantErr)
			}
			if test.wantErr != nil {
				return
			}
			if product.ID != 80003001 || product.Diamond != 500 {
				t.Fatalf("product = %+v", product)
			}
			if !reflect.DeepEqual(lines, []grant.Line{{Kind: grant.StackItem, ItemID: 50001517, Amount: 1}}) {
				t.Fatalf("lines = %+v", lines)
			}
			if gifts.giftID != 90001676 || gifts.revision != "rev" {
				t.Fatalf("gift read = %d at %q", gifts.giftID, gifts.revision)
			}
		})
	}
}

// TestResolveEventPackTxUsesTheOccurrencePinnedRevision covers the tap passing
// its active content revision: the gift must expand from the revision the
// occurrence's definition pinned when it was scheduled.
func TestResolveEventPackTxUsesTheOccurrencePinnedRevision(t *testing.T) {
	starts := time.Date(2026, 12, 5, 5, 0, 0, 0, time.UTC)
	at := starts.Add(time.Hour)
	occurrence := testOccurrence(d.TimeLimit1115ActivityID, starts)
	occurrence.DefinitionRevision = 4
	gifts := &fakeGifts{lines: []events.RewardLine{{Kind: events.RewardKindCurrency, ResourceKey: "crystal", Amount: 500}, {Kind: events.RewardKindItem, ItemID: 50001517, Amount: 1}}, found: true}
	child := Child{ActivityID: d.TimeLimit1115ActivityID, Resolver: Resolver{
		Occurrences: &fakeOccurrences{occurrence: occurrencePtr(occurrence)},
		Charges:     &fakeCharges{counts: map[int64]int64{}},
		Claims:      &fakeClaims{},
		Gifts:       gifts,
		Definitions: testDefinitions("pinned-rev"),
	}}
	a := identity.ActorContext{PlayerID: identity.PlayerID(7), LogicalServerID: identity.LogicalServerID(3)}
	if _, _, err := child.ResolveEventPackTx(context.Background(), fakeQueryer{}, a, 80003001, "active-rev", at, operation.Context{}); err != nil {
		t.Fatalf("err = %v", err)
	}
	if gifts.revision != "pinned-rev" {
		t.Fatalf("gift revision = %q, want the occurrence's pinned revision", gifts.revision)
	}
}

func TestResolveEventPackTx1163CarriesVIPExp(t *testing.T) {
	starts := time.Date(2026, 12, 5, 5, 0, 0, 0, time.UTC)
	at := starts.Add(time.Hour)
	occurrence := testOccurrence(d.GoogleAd1163ActivityID, starts)
	for _, test := range []struct {
		chargeID int64
		vipExp   int64
	}{
		{80007016, 120},
		{80007017, 300},
	} {
		gifts := &fakeGifts{lines: []events.RewardLine{{Kind: events.RewardKindItem, ItemID: 50001014, Amount: 5}}, found: true}
		child := Child{ActivityID: d.GoogleAd1163ActivityID, Resolver: Resolver{
			Occurrences: &fakeOccurrences{occurrence: occurrencePtr(occurrence)},
			Charges:     &fakeCharges{counts: map[int64]int64{}},
			Claims:      &fakeClaims{},
			Gifts:       gifts,
			Definitions: testDefinitions("rev"),
		}}
		a := identity.ActorContext{PlayerID: identity.PlayerID(7), LogicalServerID: identity.LogicalServerID(3)}
		product, _, err := child.ResolveEventPackTx(context.Background(), fakeQueryer{}, a, test.chargeID, "rev", at, operation.Context{})
		if err != nil || product.Diamond != 0 || product.VIPExp != test.vipExp {
			t.Fatalf("1163 %d product = %+v err = %v, want vip exp %d", test.chargeID, product, err, test.vipExp)
		}
	}
}

func TestResolveEventPackTxRefusesAnInactiveOccurrence(t *testing.T) {
	starts := time.Date(2026, 12, 5, 5, 0, 0, 0, time.UTC)
	child := Child{ActivityID: d.TimeLimit1115ActivityID, Resolver: Resolver{Occurrences: &fakeOccurrences{}, Charges: &fakeCharges{counts: map[int64]int64{}}, Claims: &fakeClaims{}, Gifts: &fakeGifts{found: true}, Definitions: testDefinitions("rev")}}
	a := identity.ActorContext{PlayerID: identity.PlayerID(7), LogicalServerID: identity.LogicalServerID(3)}
	if _, _, err := child.ResolveEventPackTx(context.Background(), fakeQueryer{}, a, 80003001, "rev", starts, operation.Context{}); !errors.Is(err, dp.ErrChargeRefused) {
		t.Fatalf("err = %v, want ErrChargeRefused", err)
	}
}

func TestResolveEventPackTx1233RefusesASecondChoice(t *testing.T) {
	starts := time.Date(2026, 12, 5, 5, 0, 0, 0, time.UTC)
	at := starts.Add(time.Hour)
	occurrence := testOccurrence(d.Select1233ActivityID, starts)
	gifts := &fakeGifts{lines: []events.RewardLine{{Kind: events.RewardKindItem, ItemID: 50001015, Amount: 1}}, found: true}
	claims := &fakeClaims{counts: map[int64]map[int64]int64{occurrence.ID: {81006001: 1}}}
	child := Child{
		ActivityID: d.Select1233ActivityID,
		Resolver: Resolver{
			Occurrences: &fakeOccurrences{occurrence: occurrencePtr(occurrence)},
			Charges:     &fakeCharges{counts: map[int64]int64{}},
			Claims:      claims,
			Gifts:       gifts,
			Definitions: testDefinitions("rev"),
		},
	}
	a := identity.ActorContext{PlayerID: identity.PlayerID(7), LogicalServerID: identity.LogicalServerID(3)}
	if _, _, err := child.ResolveEventPackTx(context.Background(), fakeQueryer{}, a, 81006001, "rev", at, operation.Context{}); !errors.Is(err, dp.ErrChargeRefused) {
		t.Fatalf("repeat err = %v, want ErrChargeRefused", err)
	}
	if _, _, err := child.ResolveEventPackTx(context.Background(), fakeQueryer{}, a, 81006002, "rev", at, operation.Context{}); !errors.Is(err, dp.ErrChargeRefused) {
		t.Fatalf("other choice err = %v, want ErrChargeRefused", err)
	}
}

// TestResolveEventPackTx1233CountsByOccurrenceNotBySecond covers two adjacent
// zero-diamond occurrences inside one whole second: the first occurrence's
// purchase must not block the second.
func TestResolveEventPackTx1233CountsByOccurrenceNotBySecond(t *testing.T) {
	starts := time.Date(2026, 12, 5, 5, 0, 0, 0, time.UTC)
	at := starts.Add(time.Hour)
	occurrence := testOccurrence(d.Select1233ActivityID, starts)
	occurrence.ID = 603
	gifts := &fakeGifts{lines: []events.RewardLine{{Kind: events.RewardKindItem, ItemID: 50001015, Amount: 1}}, found: true}
	claims := &fakeClaims{}
	child := Child{
		ActivityID: d.Select1233ActivityID,
		Resolver: Resolver{
			Occurrences: &fakeOccurrences{occurrence: occurrencePtr(occurrence)},
			Charges:     &fakeCharges{counts: map[int64]int64{}, from: at, to: at},
			Claims:      claims,
			Gifts:       gifts,
			Definitions: testDefinitions("rev"),
		},
	}
	a := identity.ActorContext{PlayerID: identity.PlayerID(7), LogicalServerID: identity.LogicalServerID(3)}
	if _, _, err := child.ResolveEventPackTx(context.Background(), fakeQueryer{}, a, 81006001, "rev", at, operation.Context{}); err != nil {
		t.Fatalf("first occurrence err = %v", err)
	}
	next := occurrence
	next.ID = 604
	next.StartsAt = at.Add(200 * time.Millisecond)
	child.Occurrences = &fakeOccurrences{occurrence: occurrencePtr(next)}
	if _, _, err := child.ResolveEventPackTx(context.Background(), fakeQueryer{}, a, 81006001, "rev", next.StartsAt, operation.Context{}); err != nil {
		t.Fatalf("same-second next occurrence err = %v, want a new purchase", err)
	}
	if claims.counts[603][81006001] != 1 || claims.counts[604][81006001] != 1 {
		t.Fatalf("occurrence purchase counts = %#v", claims.counts)
	}
}

func TestModuleRegisters(t *testing.T) {
	child := Child{ActivityID: d.TimeLimit1115ActivityID, Resolver: Resolver{Occurrences: &fakeOccurrences{}, Charges: &fakeCharges{}, Claims: &fakeClaims{}, Gifts: &fakeGifts{}, Definitions: testDefinitions("rev")}}
	if _, err := appevents.NewModules(append(appevents.CoreModules(), Module(child))...); err != nil {
		t.Fatal(err)
	}
}

func occurrencePtr(occurrence events.Occurrence) *events.Occurrence { return &occurrence }

func testDefinitions(contentRevision string) *fakeDefinitions {
	return &fakeDefinitions{record: &appevents.DefinitionRecord{ContentRevision: contentRevision}}
}
