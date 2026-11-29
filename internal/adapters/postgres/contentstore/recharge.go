package contentstore

import (
	"context"
	"errors"
	"sync"

	"gxb.local/backend/v2/internal/content/registry"
	"gxb.local/backend/v2/internal/foundation/eventrecharge"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const eventRechargeCapability = "EVENT_RECHARGE_I11A"

// Installed revisions are immutable, so a catalog verified once against its
// revision manifest stays valid for that revision.
var eventRechargeCatalogs sync.Map

// EventRechargeCatalogTx reads the event 1102/1103 board catalogue of the
// caller-pinned immutable revision.
func (s Store) EventRechargeCatalogTx(ctx context.Context, q tx.Queryer, revision string) (eventrecharge.Catalog, error) {
	if q == nil || len(revision) != 64 {
		return eventrecharge.Catalog{}, eventrecharge.ErrUnavailable
	}
	if cached, ok := eventRechargeCatalogs.Load(revision); ok {
		return cached.(eventrecharge.Catalog), nil
	}
	var out eventrecharge.Catalog
	e := readModeCatalog(ctx, q, revision, eventRechargeCapability, "content_event_recharge_catalogs", "event_recharge_catalog.json", &out)
	if errors.Is(e, errModeCatalog) {
		return eventrecharge.Catalog{}, eventrecharge.ErrUnavailable
	}
	if e != nil {
		return eventrecharge.Catalog{}, e
	}
	if e = out.Validate(); e != nil {
		return eventrecharge.Catalog{}, e
	}
	eventRechargeCatalogs.Store(revision, out)
	return out, nil
}

func (Store) InsertEventRecharge(ctx context.Context, t tx.Tx, b registry.Bundle) (int64, error) {
	tag, e := t.Exec(ctx, `INSERT INTO content_event_recharge_catalogs(revision_id,payload)VALUES($1,$2::jsonb)`, b.RevisionID(), string(b.EventRechargeJSON()))
	if e != nil {
		return 0, e
	}
	return tag.RowsAffected(), nil
}

const verifyEventRechargeSQL = `SELECT count(*)=1 AND COALESCE(bool_and(payload=$2::jsonb),false),count(*) FROM content_event_recharge_catalogs WHERE revision_id=$1`
