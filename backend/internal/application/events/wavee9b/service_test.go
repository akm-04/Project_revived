package wavee9b

import (
	"context"
	"errors"
	"testing"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee9b"
	"gxb.local/backend/v2/internal/domain/summon"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type stubQueryer struct{}

func (stubQueryer) QueryRow(context.Context, string, ...any) tx.Row { return nil }

type stubHeroes struct {
	catalog summon.Catalog
	err     error
}

func (s stubHeroes) SummonCatalogTx(context.Context, tx.Queryer, string) (summon.Catalog, error) {
	return s.catalog, s.err
}

type stubRewards struct{ err error }

func (s stubRewards) CheckRewardsTxAtRevision(context.Context, tx.Queryer, string, []events.RewardLine) error {
	return s.err
}

func TestCheckExchangeCatalogueMapsSummonUnavailable(t *testing.T) {
	child := &Child{
		ActivityID: d.HeroExchangeActivityID,
		Heroes:     stubHeroes{err: summon.ErrUnavailable},
		Rewards:    stubRewards{},
	}
	if err := child.CheckCatalogueTx(context.Background(), stubQueryer{}, d.HeroExchangeActivityID, "rev-missing"); !errors.Is(err, appevents.ErrCatalogueMissing) {
		t.Fatalf("summon.ErrUnavailable = %v, want %v", err, appevents.ErrCatalogueMissing)
	}

	fault := errors.New("db connection reset")
	child.Heroes = stubHeroes{err: fault}
	if err := child.CheckCatalogueTx(context.Background(), stubQueryer{}, d.HeroExchangeActivityID, "rev-fault"); !errors.Is(err, fault) {
		t.Fatalf("unexpected fault = %v, want %v", err, fault)
	}
}
