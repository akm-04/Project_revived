//go:build postgres

package main

import (
	"context"
	"time"

	appcampaign "gxb.local/backend/v2/internal/application/campaign"
	appevents "gxb.local/backend/v2/internal/application/events"
	domainevents "gxb.local/backend/v2/internal/domain/events"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// campaignDropHooks maps the events owner's typed drop hook (I11A_EVENTS_V1
// ruling 9-10, EA-8) into Campaign's own port shape.
type campaignDropHooks struct{ Hooks appevents.HookQuery }

func (hooks campaignDropHooks) DropHooksTx(ctx context.Context, q tx.Queryer, server int64, at time.Time) ([]appcampaign.DropHook, error) {
	active, err := hooks.Hooks.ActiveHookTx(ctx, q, server, domainevents.HookCampaignDropMultiplier, at)
	if err != nil {
		return nil, err
	}
	decoded := make([]appcampaign.DropHook, 0, len(active))
	for _, hook := range active {
		decoded = append(decoded, appcampaign.DropHook{Scope: hook.Scope, ItemKinds: hook.ItemKinds, Multiplier: hook.Multiplier})
	}
	return decoded, nil
}
