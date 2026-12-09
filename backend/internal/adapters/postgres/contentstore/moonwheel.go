package contentstore

import (
	"context"
	"errors"
	"sync"

	"gxb.local/backend/v2/internal/content/registry"
	"gxb.local/backend/v2/internal/foundation/eventmoonwheel"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const eventMoonwheelCapability = "EVENT_MOONWHEEL_I11A"

// Installed revisions are immutable, so a catalogue verified once against its
// revision manifest stays valid for that revision.
var eventMoonwheelCatalogs sync.Map

// EventMoonWheelCatalogTx reads the event 1090 Lucky Wheel-Moon catalogue of
// the caller-pinned immutable revision.
func (s Store) EventMoonWheelCatalogTx(ctx context.Context, q tx.Queryer, revision string) (eventmoonwheel.Catalog, error) {
	if q == nil || len(revision) != 64 {
		return eventmoonwheel.Catalog{}, eventmoonwheel.ErrUnavailable
	}
	if cached, ok := eventMoonwheelCatalogs.Load(revision); ok {
		return cached.(eventmoonwheel.Catalog), nil
	}
	var out eventmoonwheel.Catalog
	e := readModeCatalog(ctx, q, revision, eventMoonwheelCapability, "content_event_moonwheel_catalogs", "event_moonwheel_catalog.json", &out)
	if errors.Is(e, errModeCatalog) {
		return eventmoonwheel.Catalog{}, eventmoonwheel.ErrUnavailable
	}
	if e != nil {
		return eventmoonwheel.Catalog{}, e
	}
	if e = out.Validate(); e != nil {
		return eventmoonwheel.Catalog{}, e
	}
	eventMoonwheelCatalogs.Store(revision, out)
	return out, nil
}

func (Store) InsertEventMoonwheel(ctx context.Context, t tx.Tx, b registry.Bundle) (int64, error) {
	tag, e := t.Exec(ctx, `INSERT INTO content_event_moonwheel_catalogs(revision_id,payload)VALUES($1,$2::jsonb)`, b.RevisionID(), string(b.EventMoonwheelJSON()))
	if e != nil {
		return 0, e
	}
	return tag.RowsAffected(), nil
}

const verifyEventMoonwheelSQL = `SELECT count(*)=1 AND COALESCE(bool_and(payload=$2::jsonb),false),count(*) FROM content_event_moonwheel_catalogs WHERE revision_id=$1`
