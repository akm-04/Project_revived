//go:build postgres

package main

import (
	"context"
	"time"

	appcampaign "gxb.local/backend/v2/internal/application/campaign"
	"gxb.local/backend/v2/internal/application/campaigndrop"
	appevents "gxb.local/backend/v2/internal/application/events"
	domainevents "gxb.local/backend/v2/internal/domain/events"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// campaignDropOverlay reads the operator overlay in the campaign transaction.
type campaignDropOverlay interface {
	TuningCurrentTx(context.Context, tx.Queryer, bool) (campaigndrop.TuningRevision, bool, error)
}

// campaignDropHooks maps the events owner's typed drop hook (I11A_EVENTS_V1
// ruling 9-10, EA-8) and the operator campaign drop overlay into Campaign's own
// port shape. Both sources are read in the caller's transaction; the campaign
// largest-wins law then merges them.
type campaignDropHooks struct {
	Hooks   appevents.HookQuery
	Overlay campaignDropOverlay
}

func (hooks campaignDropHooks) DropHooksTx(ctx context.Context, q tx.Queryer, server int64, at time.Time) ([]appcampaign.DropHook, error) {
	active, err := hooks.Hooks.ActiveHookTx(ctx, q, server, domainevents.HookCampaignDropMultiplier, at)
	if err != nil {
		return nil, err
	}
	decoded := make([]appcampaign.DropHook, 0, len(active))
	for _, hook := range active {
		decoded = append(decoded, appcampaign.DropHook{Scope: hook.Scope, ItemKinds: hook.ItemKinds, Multiplier: hook.Multiplier})
	}
	if hooks.Overlay == nil {
		return decoded, nil
	}
	current, found, err := hooks.Overlay.TuningCurrentTx(ctx, q, false)
	if err != nil {
		return nil, err
	}
	if !found || current.Document.Validate() != nil {
		return decoded, nil
	}
	for _, row := range current.Document.Rows {
		decoded = append(decoded, appcampaign.DropHook{Scope: row.Scope, ItemKinds: row.ItemKinds, Multiplier: row.Multiplier})
	}
	return decoded, nil
}
