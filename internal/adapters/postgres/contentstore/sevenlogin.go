package contentstore

import (
	"context"
	"errors"

	"gxb.local/backend/v2/internal/adapters/postgres/kernelstore"
	"gxb.local/backend/v2/internal/content/registry"
	"gxb.local/backend/v2/internal/foundation/eventsevenlogin"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const eventSevenLoginCapability = "EVENT_SEVENLOGIN_I11A"

// EventSevenLoginCatalogTx reads the event 1003 seven-day login catalogue of
// the caller-pinned immutable revision. It never falls back to the active
// revision and decodes its own copy per read.
func (Store) EventSevenLoginCatalogTx(ctx context.Context, q tx.Queryer, revision string) (eventsevenlogin.Catalog, error) {
	if q == nil || len(revision) != 64 {
		return eventsevenlogin.Catalog{}, eventsevenlogin.ErrUnavailable
	}
	var out eventsevenlogin.Catalog
	e := readModeCatalog(ctx, q, revision, eventSevenLoginCapability, "content_event_sevenlogin_catalogs", "event_sevenlogin_catalog.json", &out)
	if errors.Is(e, errModeCatalog) || errors.Is(e, errModeCatalogCorrupt) || errors.Is(e, kernelstore.ErrNoRows) {
		return eventsevenlogin.Catalog{}, eventsevenlogin.ErrUnavailable
	}
	if e != nil {
		return eventsevenlogin.Catalog{}, e
	}
	if e = out.Validate(); e != nil {
		return eventsevenlogin.Catalog{}, e
	}
	return out, nil
}

func (Store) InsertEventSevenLogin(ctx context.Context, t tx.Tx, b registry.Bundle) (int64, error) {
	tag, e := t.Exec(ctx, `INSERT INTO content_event_sevenlogin_catalogs(revision_id,payload)VALUES($1,$2::jsonb)`, b.RevisionID(), string(b.EventSevenLoginJSON()))
	if e != nil {
		return 0, e
	}
	return tag.RowsAffected(), nil
}

const verifyEventSevenLoginSQL = `SELECT count(*)=1 AND COALESCE(bool_and(payload=$2::jsonb),false),count(*) FROM content_event_sevenlogin_catalogs WHERE revision_id=$1`
