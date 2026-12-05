package contentstore

import (
	"context"
	"errors"
	"sync"

	"gxb.local/backend/v2/internal/content/registry"
	"gxb.local/backend/v2/internal/foundation/eventnewdate"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const eventNewDateCapability = "EVENT_NEWDATE_I11A"

// Installed revisions are immutable, so a catalogue verified once against its
// revision manifest stays valid for that revision.
var eventNewDateCatalogs sync.Map

// EventNewDateCatalogTx reads the 1107/1126 partner-dating catalogue of the
// caller-pinned immutable revision.
func (s Store) EventNewDateCatalogTx(ctx context.Context, q tx.Queryer, revision string) (eventnewdate.Catalog, error) {
	if q == nil || len(revision) != 64 {
		return eventnewdate.Catalog{}, eventnewdate.ErrUnavailable
	}
	if cached, ok := eventNewDateCatalogs.Load(revision); ok {
		return cached.(eventnewdate.Catalog), nil
	}
	var out eventnewdate.Catalog
	e := readModeCatalog(ctx, q, revision, eventNewDateCapability, "content_event_newdate_catalogs", "event_newdate_catalog.json", &out)
	if errors.Is(e, errModeCatalog) {
		return eventnewdate.Catalog{}, eventnewdate.ErrUnavailable
	}
	if e != nil {
		return eventnewdate.Catalog{}, e
	}
	if e = out.Validate(); e != nil {
		return eventnewdate.Catalog{}, e
	}
	eventNewDateCatalogs.Store(revision, out)
	return out, nil
}

// InsertEventNewDate writes the dating catalogue of one bundle revision.
func (Store) InsertEventNewDate(ctx context.Context, t tx.Tx, b registry.Bundle) (int64, error) {
	tag, e := t.Exec(ctx, `INSERT INTO content_event_newdate_catalogs(revision_id,payload)VALUES($1,$2::jsonb)`, b.RevisionID(), string(b.EventNewDateJSON()))
	if e != nil {
		return 0, e
	}
	return tag.RowsAffected(), e
}

const verifyEventNewDateSQL = `SELECT count(*)=1 AND COALESCE(bool_and(payload=$2::jsonb),false),count(*) FROM content_event_newdate_catalogs WHERE revision_id=$1`
