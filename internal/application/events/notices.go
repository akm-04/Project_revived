package events

import (
	"context"
	"strconv"
	"strings"
	"time"

	"gxb.local/backend/v2/internal/application/operatorcatalog"
	apppublication "gxb.local/backend/v2/internal/application/publication"
	"gxb.local/backend/v2/internal/domain/events"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// BannerLookup resolves an activity's recovered banner through the OTA res
// index, so a notice never invents art.
type BannerLookup interface {
	ActivityBanner(context.Context, int64) (string, string, bool)
}

// NoticeSource answers the publication auto-notice builder from the events
// owner's own rows plus the operator name source and the OTA banner index.
type NoticeSource struct {
	Store     Store
	Runs      RunService
	Catalogue operatorcatalog.Document
	Banners   BannerLookup
}

// NoticeOccurrencesTx reads the events that are running or scheduled now, with
// their name and recovered banner.
func (source NoticeSource) NoticeOccurrencesTx(ctx context.Context, query tx.Queryer, serverID int64, at time.Time) ([]apppublication.NoticeOccurrence, error) {
	if source.Store == nil || query == nil || serverID <= 0 || at.IsZero() {
		return nil, ErrUnavailable
	}
	occurrences, err := source.Store.NoticeWindowTx(ctx, query, serverID, at)
	if err != nil {
		return nil, err
	}
	names := make(map[int64]string, len(occurrences))
	out := make([]apppublication.NoticeOccurrence, 0, len(occurrences))
	for _, row := range occurrences {
		name, known := names[row.ActivityID]
		if !known {
			name = source.activityName(ctx, query, row)
			names[row.ActivityID] = name
		}
		notice := apppublication.NoticeOccurrence{Occurrence: row, Name: name}
		if source.Banners != nil {
			if picture, small, found := source.Banners.ActivityBanner(ctx, row.ActivityID); found {
				notice.PictureURL, notice.SmallURL = picture, small
			}
		}
		out = append(out, notice)
	}
	return out, nil
}

func (source NoticeSource) activityName(ctx context.Context, query tx.Queryer, occurrence events.Occurrence) string {
	if occurrence.RunID != nil && source.Runs != nil {
		if view, err := source.Runs.Show(ctx, query, *occurrence.RunID); err == nil && strings.TrimSpace(view.Name) != "" {
			return strings.TrimSpace(view.Name)
		}
	}
	if entry, found := source.Catalogue.Lookup(strconv.FormatInt(occurrence.ActivityID, 10)); found && strings.TrimSpace(entry.Name) != "" {
		return strings.TrimSpace(entry.Name)
	}
	return "Activity " + strconv.FormatInt(occurrence.ActivityID, 10)
}
