package monthgift

import (
	"context"
	"errors"
	"testing"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/monthgift"
	"gxb.local/backend/v2/internal/domain/identity"
	itemsenergy "gxb.local/backend/v2/internal/domain/itemsenergy"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type stubQueryer struct{ tx.Queryer }

type stubGifts struct {
	present map[int64]bool
}

func (g stubGifts) GiftLinesTxAtRevision(_ context.Context, _ tx.Queryer, _ string, giftID int64, _ itemsenergy.UniformSource) ([]events.RewardLine, bool, error) {
	if g.present[giftID] {
		return []events.RewardLine{{Kind: events.RewardKindItem, ItemID: 50001002, Amount: 1}}, true, nil
	}
	return nil, false, nil
}

type stubStacks struct {
	quantity int64
}

func (s stubStacks) ReadStackTx(context.Context, tx.Queryer, identity.PlayerID, int64) (economy.StackState, bool, error) {
	if s.quantity <= 0 {
		return economy.StackState{}, false, nil
	}
	return economy.StackState{Quantity: s.quantity}, true, nil
}

type stubClaims struct {
	claims []appevents.Claim
}

func (s stubClaims) ClaimsForPlayerTx(context.Context, tx.Queryer, int64, int64, int) ([]appevents.Claim, error) {
	return s.claims, nil
}

func TestModuleRegistration(t *testing.T) {
	child := &Child{}
	module := Module(child)
	if module.ActivityID != d.ActivityID || module.Archetype != events.ArchetypeMinigame {
		t.Fatalf("module = %+v", module)
	}
	if module.Details != child || module.Minigame != child || module.Catalogue != child {
		t.Fatal("module capabilities are not the child")
	}
	modules, err := appevents.NewModules(module)
	if err != nil {
		t.Fatal(err)
	}
	if modules.Catalogue(d.ActivityID) == nil {
		t.Fatal("catalogue capability missing")
	}
}

func TestCheckCatalogueTxRefusesMissingGift(t *testing.T) {
	present := map[int64]bool{}
	for _, row := range d.Rows() {
		present[row.GiftID] = true
	}
	child := &Child{Gifts: stubGifts{present: present}}
	if err := child.CheckCatalogueTx(context.Background(), stubQueryer{}, d.ActivityID, "rev-new"); err != nil {
		t.Fatalf("all gifts present: %v", err)
	}
	delete(present, d.Rows()[0].GiftID)
	if err := child.CheckCatalogueTx(context.Background(), stubQueryer{}, d.ActivityID, "rev-old"); !errors.Is(err, appevents.ErrCatalogueMissing) {
		t.Fatalf("missing gift = %v, want ErrCatalogueMissing", err)
	}
	if err := child.CheckCatalogueTx(context.Background(), stubQueryer{}, 1004, "rev-new"); !errors.Is(err, appevents.ErrCatalogueMissing) {
		t.Fatalf("wrong activity = %v, want ErrCatalogueMissing", err)
	}
}

func TestExactDetailsTxProjectsOwnershipAndClaims(t *testing.T) {
	child := &Child{
		Stacks: stubStacks{quantity: 1},
		Claims: stubClaims{claims: []appevents.Claim{
			{Tier: 1, Period: appevents.ClaimPeriodPermanent},
			{Tier: 4, Period: "day:1"},
		}},
	}
	occurrence := events.Occurrence{ID: 9, ActivityID: d.ActivityID, StartsAt: time.Date(2026, 12, 1, 5, 0, 0, 0, time.UTC)}
	details, err := child.ExactDetailsTx(context.Background(), stubQueryer{}, identity.PlayerID(7), occurrence, appevents.DefinitionRecord{}, occurrence.StartsAt)
	if err != nil {
		t.Fatal(err)
	}
	if details["is_buy"] != int64(1) {
		t.Fatalf("details = %#v", details)
	}
	flags := details["is_award"].([]int64)
	if flags[0] != 1 || flags[3] != 0 {
		t.Fatalf("flags = %v", flags)
	}
	child.Stacks = stubStacks{}
	unbought, err := child.ExactDetailsTx(context.Background(), stubQueryer{}, identity.PlayerID(7), occurrence, appevents.DefinitionRecord{}, occurrence.StartsAt)
	if err != nil {
		t.Fatal(err)
	}
	if unbought["is_buy"] != int64(0) {
		t.Fatalf("unbought = %#v", unbought)
	}
}
