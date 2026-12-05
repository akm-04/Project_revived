package onlinegift

import (
	"context"
	"errors"
	"testing"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/onlinegift"
	itemsenergy "gxb.local/backend/v2/internal/domain/itemsenergy"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type stubQueryer struct{ tx.Queryer }

type stubGifts struct {
	present map[int64]bool
}

func (g stubGifts) GiftLinesTxAtRevision(_ context.Context, _ tx.Queryer, _ string, giftID int64, _ itemsenergy.UniformSource) ([]events.RewardLine, bool, error) {
	if g.present[giftID] {
		return []events.RewardLine{{Kind: "resource", ResourceKey: "coin", Amount: 100}}, true, nil
	}
	return nil, false, nil
}

func TestModuleRegistration(t *testing.T) {
	child := &Child{}
	module := Module(child)
	if module.ActivityID != d.ActivityID || module.Archetype != events.ArchetypeMinigame {
		t.Fatalf("module = %+v", module)
	}
	if module.Details != child || module.Minigame != child || module.TransactionalClaims != child || module.Catalogue != child {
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
}
