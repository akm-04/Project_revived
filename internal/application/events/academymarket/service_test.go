package academymarket

import (
	"context"
	"errors"
	"testing"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/academymarket"
	"gxb.local/backend/v2/internal/domain/events/skinrun"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type marketStoreFake struct {
	cart    d.Cart
	self    map[int64]int64
	all     map[int64]int64
	cartSet bool
}

func (f *marketStoreFake) ReadMarketCartTx(context.Context, tx.Queryer, int64, identity.PlayerID) (d.Cart, bool, error) {
	return f.cart, f.cartSet, nil
}
func (f *marketStoreFake) LockMarketCartTx(context.Context, tx.Tx, int64, identity.PlayerID, d.Cart, time.Time) (d.Cart, error) {
	return f.cart, nil
}
func (f *marketStoreFake) SaveMarketCartTx(context.Context, tx.Tx, int64, identity.PlayerID, d.Cart, time.Time) error {
	return nil
}
func (f *marketStoreFake) ReadMarketPlayerBuysTx(context.Context, tx.Queryer, int64, identity.PlayerID) (map[int64]int64, error) {
	return f.self, nil
}
func (f *marketStoreFake) LockMarketPlayerBuysTx(context.Context, tx.Tx, int64, identity.PlayerID, []int64, time.Time) (map[int64]int64, error) {
	return f.self, nil
}
func (f *marketStoreFake) SaveMarketPlayerBuysTx(context.Context, tx.Tx, int64, identity.PlayerID, map[int64]int64, time.Time) error {
	return nil
}
func (f *marketStoreFake) ReadMarketServerBuysTx(context.Context, tx.Queryer, int64) (map[int64]int64, error) {
	return f.all, nil
}
func (f *marketStoreFake) LockMarketServerBuysTx(context.Context, tx.Tx, int64, []int64, time.Time) (map[int64]int64, error) {
	return f.all, nil
}
func (f *marketStoreFake) SaveMarketServerBuysTx(context.Context, tx.Tx, int64, map[int64]int64, time.Time) error {
	return nil
}
func (f *marketStoreFake) PurgeMarketSettledTx(context.Context, tx.Tx, time.Time, int) (int64, error) {
	return 0, nil
}

type detailsQuery struct{}

func (detailsQuery) QueryRow(context.Context, string, ...any) tx.Row { return nil }

func TestAcademyMarketDetailsProjectsItemStates(t *testing.T) {
	store := &marketStoreFake{self: map[int64]int64{3: 2}, all: map[int64]int64{3: 40}}
	child := &Child{Store: store}
	occurrence := events.Occurrence{ID: 21, ActivityID: d.ActivityID}
	body, err := child.DetailsTx(context.Background(), detailsQuery{}, 100001, occurrence, time.Unix(1_700_000_000, 0))
	if err != nil {
		t.Fatal(err)
	}
	states, ok := body["item_states"].(map[string]any)
	if !ok {
		t.Fatalf("item_states = %#v", body["item_states"])
	}
	self, ok := states["self_buy_times"].([]int64)
	if !ok || len(self) != d.Slots || self[2] != 2 {
		t.Fatalf("self_buy_times = %#v", states["self_buy_times"])
	}
	all, ok := states["all_buy_times"].([]int64)
	if !ok || len(all) != d.Slots || all[2] != 40 {
		t.Fatalf("all_buy_times = %#v", states["all_buy_times"])
	}
}

type runsFake struct {
	stored *skinrun.Stored
}

func (fake *runsFake) SkinRunTx(context.Context, tx.Queryer, int64) (*skinrun.Stored, error) {
	return fake.stored, nil
}

func pinnedMarketDefinition() skinrun.Definition {
	return skinrun.Definition{
		Template: skinrun.TemplateAcademyMarket, ActivityID: skinrun.ActivityAcademyMarket, Name: "Academy Supermarket",
		MarketRows: []skinrun.MarketRow{
			{ID: 1, ItemID: 50005021, Name: "Snow Shoveler", Num: 1, Price: 4388, PersonalLimit: 1, AllserverLimit: -1},
			{ID: 2, ItemID: 10001035, Name: "Sonya", Num: 1, Price: 4388, PersonalLimit: 1, AllserverLimit: -1, Hero: true},
			{ID: 3, ItemID: 50001472, Name: "Sweet Devil", Num: 1, Price: 4268, PersonalLimit: 1, AllserverLimit: -1},
		},
	}
}

func TestAcademyMarketDetailsUsePinnedRunCatalogue(t *testing.T) {
	sha := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	store := &marketStoreFake{self: map[int64]int64{2: 1}, all: map[int64]int64{2: 5}}
	child := &Child{Store: store, Runs: &runsFake{stored: &skinrun.Stored{ActivityID: d.ActivityID, SHA256: sha, Definition: pinnedMarketDefinition()}}}
	runID := int64(9)
	occurrence := events.Occurrence{ID: 21, ActivityID: d.ActivityID, RunID: &runID, RunSHA256: &sha}
	body, err := child.DetailsTx(context.Background(), detailsQuery{}, 100001, occurrence, time.Unix(1_700_000_000, 0))
	if err != nil {
		t.Fatal(err)
	}
	states, ok := body["item_states"].(map[string]any)
	if !ok {
		t.Fatalf("item_states = %#v", body["item_states"])
	}
	self, ok := states["self_buy_times"].([]int64)
	if !ok || len(self) != 3 || self[1] != 1 {
		t.Fatalf("self_buy_times = %#v", states["self_buy_times"])
	}
}

func TestAcademyMarketPinnedRunHashMustMatch(t *testing.T) {
	sha := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	other := "fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210"
	store := &marketStoreFake{self: map[int64]int64{}, all: map[int64]int64{}}
	child := &Child{Store: store, Runs: &runsFake{stored: &skinrun.Stored{ActivityID: d.ActivityID, SHA256: sha, Definition: pinnedMarketDefinition()}}}
	runID := int64(9)
	occurrence := events.Occurrence{ID: 21, ActivityID: d.ActivityID, RunID: &runID, RunSHA256: &other}
	if _, err := child.DetailsTx(context.Background(), detailsQuery{}, 100001, occurrence, time.Unix(1_700_000_000, 0)); !errors.Is(err, d.ErrUnavailable) {
		t.Fatalf("mismatched pin = %v", err)
	}
	child.Runs = nil
	if _, err := child.DetailsTx(context.Background(), detailsQuery{}, 100001, occurrence, time.Unix(1_700_000_000, 0)); !errors.Is(err, d.ErrUnavailable) {
		t.Fatalf("missing runs port = %v", err)
	}
}

func TestAcademyMarketCatalogueGateRequiresRevision(t *testing.T) {
	child := &Child{}
	if err := child.CheckCatalogueTx(context.Background(), detailsQuery{}, d.ActivityID, "rev"); err != nil {
		t.Fatalf("gate = %v", err)
	}
	if err := child.CheckCatalogueTx(context.Background(), detailsQuery{}, d.ActivityID, ""); !errors.Is(err, appevents.ErrCatalogueMissing) {
		t.Fatalf("empty revision = %v", err)
	}
	if err := child.CheckCatalogueTx(context.Background(), detailsQuery{}, 1180, "rev"); !errors.Is(err, appevents.ErrCatalogueMissing) {
		t.Fatalf("wrong activity = %v", err)
	}
}
