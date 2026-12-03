package contentstore

import (
	"context"
	"errors"

	"gxb.local/backend/v2/internal/adapters/postgres/kernelstore"
	"gxb.local/backend/v2/internal/content/registry"
	"gxb.local/backend/v2/internal/foundation/eventrechargeboard"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const eventRechargeboardCapability = "EVENT_RECHARGEBOARD_I11A"

// EventRechargeboardCatalogTx reads the event 1058/1072/1073 board catalogue of
// the caller-pinned immutable revision. It never falls back to the active
// revision and deliberately does not memoize: every read decodes its own copy,
// so a caller that mutates the returned slices cannot poison another reader.
func (Store) EventRechargeboardCatalogTx(ctx context.Context, q tx.Queryer, revision string) (eventrechargeboard.Catalog, error) {
	if q == nil || len(revision) != 64 {
		return eventrechargeboard.Catalog{}, eventrechargeboard.ErrUnavailable
	}
	var out eventrechargeboard.Catalog
	e := readModeCatalog(ctx, q, revision, eventRechargeboardCapability, "content_event_rechargeboard_catalogs", "event_rechargeboard_catalog.json", &out)
	if errors.Is(e, errModeCatalog) || errors.Is(e, errModeCatalogCorrupt) || errors.Is(e, kernelstore.ErrNoRows) {
		return eventrechargeboard.Catalog{}, eventrechargeboard.ErrUnavailable
	}
	if e != nil {
		return eventrechargeboard.Catalog{}, e
	}
	if e = out.Validate(); e != nil {
		return eventrechargeboard.Catalog{}, e
	}
	return out, nil
}

func (Store) InsertEventRechargeboard(ctx context.Context, t tx.Tx, b registry.Bundle) (int64, error) {
	tag, e := t.Exec(ctx, `INSERT INTO content_event_rechargeboard_catalogs(revision_id,payload)VALUES($1,$2::jsonb)`, b.RevisionID(), string(b.EventRechargeboardJSON()))
	if e != nil {
		return 0, e
	}
	return tag.RowsAffected(), nil
}

const verifyEventRechargeboardSQL = `SELECT count(*)=1 AND COALESCE(bool_and(payload=$2::jsonb),false),count(*) FROM content_event_rechargeboard_catalogs WHERE revision_id=$1`
