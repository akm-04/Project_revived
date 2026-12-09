package contentstore

import (
	"context"
	"errors"
	"sync"

	"gxb.local/backend/v2/internal/content/registry"
	"gxb.local/backend/v2/internal/foundation/eventnewsevenlogin"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const eventNewSevenLoginCapability = "EVENT_NEWSEVENLOGIN_I11A"

// Installed revisions are immutable, so a catalogue verified once against its
// revision manifest stays valid for that revision.
var eventNewSevenLoginCatalogs sync.Map

// EventNewSevenLoginCatalogTx reads the event 1200 account seven-day login
// catalogue of the caller-pinned immutable revision.
func (s Store) EventNewSevenLoginCatalogTx(ctx context.Context, q tx.Queryer, revision string) (eventnewsevenlogin.Catalog, error) {
	if q == nil || len(revision) != 64 {
		return eventnewsevenlogin.Catalog{}, eventnewsevenlogin.ErrUnavailable
	}
	if cached, ok := eventNewSevenLoginCatalogs.Load(revision); ok {
		return cached.(eventnewsevenlogin.Catalog), nil
	}
	var out eventnewsevenlogin.Catalog
	e := readModeCatalog(ctx, q, revision, eventNewSevenLoginCapability, "content_event_newsevenlogin_catalogs", "event_newsevenlogin_catalog.json", &out)
	if errors.Is(e, errModeCatalog) {
		return eventnewsevenlogin.Catalog{}, eventnewsevenlogin.ErrUnavailable
	}
	if e != nil {
		return eventnewsevenlogin.Catalog{}, e
	}
	if e = out.Validate(); e != nil {
		return eventnewsevenlogin.Catalog{}, e
	}
	eventNewSevenLoginCatalogs.Store(revision, out)
	return out, nil
}

// InsertEventNewSevenLogin writes the event 1200 catalogue of one bundle
// revision.
func (Store) InsertEventNewSevenLogin(ctx context.Context, t tx.Tx, b registry.Bundle) (int64, error) {
	tag, e := t.Exec(ctx, `INSERT INTO content_event_newsevenlogin_catalogs(revision_id,payload)VALUES($1,$2::jsonb)`, b.RevisionID(), string(b.EventNewSevenLoginJSON()))
	if e != nil {
		return 0, e
	}
	return tag.RowsAffected(), e
}

const verifyEventNewSevenLoginSQL = `SELECT count(*)=1 AND COALESCE(bool_and(payload=$2::jsonb),false),count(*) FROM content_event_newsevenlogin_catalogs WHERE revision_id=$1`
