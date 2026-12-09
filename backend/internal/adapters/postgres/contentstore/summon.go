package contentstore

import (
	"context"
	"errors"
	"sync"

	"gxb.local/backend/v2/internal/adapters/postgres/kernelstore"
	"gxb.local/backend/v2/internal/content/registry"
	"gxb.local/backend/v2/internal/domain/summon"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const summonCapability = "SUMMON_GACHA_I9_3E"

// Installed revisions are immutable, so a catalog verified once against its
// revision manifest stays valid for that revision.
var summonCatalogs sync.Map

// SummonCatalogTx reads only the caller-pinned immutable revision.
func (s Store) SummonCatalogTx(ctx context.Context, q tx.Queryer, revision string) (summon.Catalog, error) {
	if q == nil || len(revision) != 64 {
		return summon.Catalog{}, summon.ErrUnavailable
	}
	if cached, ok := summonCatalogs.Load(revision); ok {
		return cached.(summon.Catalog), nil
	}
	var out summon.Catalog
	e := readModeCatalog(ctx, q, revision, summonCapability, "content_summon_catalogs", "summon_catalog.json", &out)
	if errors.Is(e, errModeCatalog) || errors.Is(e, kernelstore.ErrNoRows) {
		return summon.Catalog{}, summon.ErrUnavailable
	}
	if e != nil {
		return summon.Catalog{}, e
	}
	if e = out.Validate(); e != nil {
		return summon.Catalog{}, e
	}
	summonCatalogs.Store(revision, out)
	return out, nil
}

// HeroStoneTx reads the client hero:stoneID mapping of one hero table id
// (xyd.tables.hero:stoneID) from the caller-pinned summon catalogue, which
// carries every partner and super-partner stone item.
func (s Store) HeroStoneTx(ctx context.Context, q tx.Queryer, revision string, tableID int64) (int64, bool, error) {
	if q == nil || len(revision) != 64 || tableID <= 0 {
		return 0, false, errors.New("content store: invalid Hero stone lookup")
	}
	catalog, err := s.SummonCatalogTx(ctx, q, revision)
	if err != nil {
		return 0, false, err
	}
	hero, found := catalog.Hero(tableID)
	if !found || hero.StoneItemID <= 0 {
		return 0, false, nil
	}
	return hero.StoneItemID, true, nil
}

func (Store) InsertSummon(ctx context.Context, t tx.Tx, b registry.Bundle) (int64, error) {
	tag, e := t.Exec(ctx, `INSERT INTO content_summon_catalogs(revision_id,payload)VALUES($1,$2::jsonb)`, b.RevisionID(), string(b.SummonJSON()))
	if e != nil {
		return 0, e
	}
	return tag.RowsAffected(), nil
}

const verifySummonSQL = `SELECT count(*)=1 AND COALESCE(bool_and(payload=$2::jsonb),false),count(*) FROM content_summon_catalogs WHERE revision_id=$1`
