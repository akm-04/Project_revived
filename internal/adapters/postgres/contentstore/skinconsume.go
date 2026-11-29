package contentstore

import (
	"context"
	"errors"
	"sync"

	"gxb.local/backend/v2/internal/content/registry"
	"gxb.local/backend/v2/internal/foundation/eventskinconsume"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const eventSkinconsumeCapability = "EVENT_SKINCONSUME_I11A"

// Installed revisions are immutable, so a catalogue verified once against its
// revision manifest stays valid for that revision.
var eventSkinconsumeCatalogs sync.Map

// EventSkinconsumeCatalogTx reads the event 1149 skin-consume catalogue of the
// caller-pinned immutable revision.
func (s Store) EventSkinconsumeCatalogTx(ctx context.Context, q tx.Queryer, revision string) (eventskinconsume.Catalog, error) {
	if q == nil || len(revision) != 64 {
		return eventskinconsume.Catalog{}, eventskinconsume.ErrUnavailable
	}
	if cached, ok := eventSkinconsumeCatalogs.Load(revision); ok {
		return cached.(eventskinconsume.Catalog), nil
	}
	var out eventskinconsume.Catalog
	e := readModeCatalog(ctx, q, revision, eventSkinconsumeCapability, "content_event_skinconsume_catalogs", "event_skinconsume_catalog.json", &out)
	if errors.Is(e, errModeCatalog) {
		return eventskinconsume.Catalog{}, eventskinconsume.ErrUnavailable
	}
	if e != nil {
		return eventskinconsume.Catalog{}, e
	}
	if e = out.Validate(); e != nil {
		return eventskinconsume.Catalog{}, e
	}
	eventSkinconsumeCatalogs.Store(revision, out)
	return out, nil
}

func (Store) InsertEventSkinconsume(ctx context.Context, t tx.Tx, b registry.Bundle) (int64, error) {
	tag, e := t.Exec(ctx, `INSERT INTO content_event_skinconsume_catalogs(revision_id,payload)VALUES($1,$2::jsonb)`, b.RevisionID(), string(b.EventSkinconsumeJSON()))
	if e != nil {
		return 0, e
	}
	return tag.RowsAffected(), nil
}

const verifyEventSkinconsumeSQL = `SELECT count(*)=1 AND COALESCE(bool_and(payload=$2::jsonb),false),count(*) FROM content_event_skinconsume_catalogs WHERE revision_id=$1`
