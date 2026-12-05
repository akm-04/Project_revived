package contentstore

import (
	"context"
	"errors"
	"sync"

	"gxb.local/backend/v2/internal/content/registry"
	"gxb.local/backend/v2/internal/foundation/eventpetgift"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const eventPetgiftCapability = "EVENT_PETGIFT_I11A"

// Installed revisions are immutable, so a catalogue verified once against its
// revision manifest stays valid for that revision.
var eventPetgiftCatalogs sync.Map

// EventPetgiftCatalogTx reads the event 1057 pet-gift catalogue of the
// caller-pinned immutable revision.
func (s Store) EventPetgiftCatalogTx(ctx context.Context, q tx.Queryer, revision string) (eventpetgift.Catalog, error) {
	if q == nil || len(revision) != 64 {
		return eventpetgift.Catalog{}, eventpetgift.ErrUnavailable
	}
	if cached, ok := eventPetgiftCatalogs.Load(revision); ok {
		return cached.(eventpetgift.Catalog), nil
	}
	var out eventpetgift.Catalog
	e := readModeCatalog(ctx, q, revision, eventPetgiftCapability, "content_event_petgift_catalogs", "event_petgift_catalog.json", &out)
	if errors.Is(e, errModeCatalog) {
		return eventpetgift.Catalog{}, eventpetgift.ErrUnavailable
	}
	if e != nil {
		return eventpetgift.Catalog{}, e
	}
	if e = out.Validate(); e != nil {
		return eventpetgift.Catalog{}, e
	}
	eventPetgiftCatalogs.Store(revision, out)
	return out, nil
}

func (Store) InsertEventPetgift(ctx context.Context, t tx.Tx, b registry.Bundle) (int64, error) {
	tag, e := t.Exec(ctx, `INSERT INTO content_event_petgift_catalogs(revision_id,payload)VALUES($1,$2::jsonb)`, b.RevisionID(), string(b.EventPetgiftJSON()))
	if e != nil {
		return 0, e
	}
	return tag.RowsAffected(), e
}

const verifyEventPetgiftSQL = `SELECT count(*)=1 AND COALESCE(bool_and(payload=$2::jsonb),false),count(*) FROM content_event_petgift_catalogs WHERE revision_id=$1`
