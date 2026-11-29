package contentstore

import (
	"context"
	"errors"
	"sync"

	"gxb.local/backend/v2/internal/content/registry"
	d "gxb.local/backend/v2/internal/domain/events/lvbu"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const eventLvbuCapability = "EVENT_LVBU_I11A"

// Installed revisions are immutable, so a catalog verified once against its
// revision manifest stays valid for that revision.
var eventLvbuCatalogs sync.Map

// EventLvbuCatalogTx reads only the caller-pinned immutable revision.
func (s Store) EventLvbuCatalogTx(ctx context.Context, q tx.Queryer, revision string) (d.Catalog, error) {
	if q == nil || len(revision) != 64 {
		return d.Catalog{}, d.ErrUnavailable
	}
	if cached, ok := eventLvbuCatalogs.Load(revision); ok {
		return cached.(d.Catalog), nil
	}
	var out d.Catalog
	e := readModeCatalog(ctx, q, revision, eventLvbuCapability, "content_event_lvbu_catalogs", "event_lvbu_catalog.json", &out)
	if errors.Is(e, errModeCatalog) {
		return d.Catalog{}, d.ErrUnavailable
	}
	if e != nil {
		return d.Catalog{}, e
	}
	if e = out.Validate(); e != nil {
		return d.Catalog{}, e
	}
	eventLvbuCatalogs.Store(revision, out)
	return out, nil
}

func (Store) InsertEventLvbu(ctx context.Context, t tx.Tx, b registry.Bundle) (int64, error) {
	tag, e := t.Exec(ctx, `INSERT INTO content_event_lvbu_catalogs(revision_id,payload)VALUES($1,$2::jsonb)`, b.RevisionID(), string(b.EventLvbuJSON()))
	if e != nil {
		return 0, e
	}
	return tag.RowsAffected(), nil
}

const verifyEventLvbuSQL = `SELECT count(*)=1 AND COALESCE(bool_and(payload=$2::jsonb),false),count(*) FROM content_event_lvbu_catalogs WHERE revision_id=$1`
