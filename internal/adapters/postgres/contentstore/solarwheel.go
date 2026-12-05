package contentstore

import (
	"context"
	"errors"
	"sync"

	"gxb.local/backend/v2/internal/content/registry"
	"gxb.local/backend/v2/internal/foundation/eventsolarwheel"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const eventSolarwheelCapability = "EVENT_SOLARWHEEL_I11A"

// Installed revisions are immutable, so a catalogue verified once against its
// revision manifest stays valid for that revision.
var eventSolarwheelCatalogs sync.Map

// EventSolarWheelCatalogTx reads the event 1100 Lucky Wheel-Solar catalogue of
// the caller-pinned immutable revision.
func (s Store) EventSolarWheelCatalogTx(ctx context.Context, q tx.Queryer, revision string) (eventsolarwheel.Catalog, error) {
	if q == nil || len(revision) != 64 {
		return eventsolarwheel.Catalog{}, eventsolarwheel.ErrUnavailable
	}
	if cached, ok := eventSolarwheelCatalogs.Load(revision); ok {
		return cached.(eventsolarwheel.Catalog), nil
	}
	var out eventsolarwheel.Catalog
	e := readModeCatalog(ctx, q, revision, eventSolarwheelCapability, "content_event_solarwheel_catalogs", "event_solarwheel_catalog.json", &out)
	if errors.Is(e, errModeCatalog) {
		return eventsolarwheel.Catalog{}, eventsolarwheel.ErrUnavailable
	}
	if e != nil {
		return eventsolarwheel.Catalog{}, e
	}
	if e = out.Validate(); e != nil {
		return eventsolarwheel.Catalog{}, e
	}
	eventSolarwheelCatalogs.Store(revision, out)
	return out, nil
}

func (Store) InsertEventSolarwheel(ctx context.Context, t tx.Tx, b registry.Bundle) (int64, error) {
	tag, e := t.Exec(ctx, `INSERT INTO content_event_solarwheel_catalogs(revision_id,payload)VALUES($1,$2::jsonb)`, b.RevisionID(), string(b.EventSolarwheelJSON()))
	if e != nil {
		return 0, e
	}
	return tag.RowsAffected(), nil
}

const verifyEventSolarwheelSQL = `SELECT count(*)=1 AND COALESCE(bool_and(payload=$2::jsonb),false),count(*) FROM content_event_solarwheel_catalogs WHERE revision_id=$1`
