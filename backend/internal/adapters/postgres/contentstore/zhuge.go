package contentstore

import (
	"context"
	"errors"
	"sync"

	"gxb.local/backend/v2/internal/content/registry"
	d "gxb.local/backend/v2/internal/domain/events/zhuge"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const eventZhugeCapability = "EVENT_ZHUGE_I11A"

// Installed revisions are immutable, so a catalog verified once against its
// revision manifest stays valid for that revision.
var eventZhugeCatalogs sync.Map

// EventZhugeCatalogTx reads only the caller-pinned immutable revision.
func (s Store) EventZhugeCatalogTx(ctx context.Context, q tx.Queryer, revision string) (d.Catalog, error) {
	if q == nil || len(revision) != 64 {
		return d.Catalog{}, d.ErrUnavailable
	}
	if cached, ok := eventZhugeCatalogs.Load(revision); ok {
		return cached.(d.Catalog), nil
	}
	var out d.Catalog
	e := readModeCatalog(ctx, q, revision, eventZhugeCapability, "content_event_zhuge_catalogs", "event_zhuge_catalog.json", &out)
	if errors.Is(e, errModeCatalog) {
		return d.Catalog{}, d.ErrUnavailable
	}
	if e != nil {
		return d.Catalog{}, e
	}
	if e = out.Validate(); e != nil {
		return d.Catalog{}, e
	}
	eventZhugeCatalogs.Store(revision, out)
	return out, nil
}

func (Store) InsertEventZhuge(ctx context.Context, t tx.Tx, b registry.Bundle) (int64, error) {
	tag, e := t.Exec(ctx, `INSERT INTO content_event_zhuge_catalogs(revision_id,payload)VALUES($1,$2::jsonb)`, b.RevisionID(), string(b.EventZhugeJSON()))
	if e != nil {
		return 0, e
	}
	return tag.RowsAffected(), nil
}

const verifyEventZhugeSQL = `SELECT count(*)=1 AND COALESCE(bool_and(payload=$2::jsonb),false),count(*) FROM content_event_zhuge_catalogs WHERE revision_id=$1`
