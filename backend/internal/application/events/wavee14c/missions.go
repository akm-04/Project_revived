package wavee14c

import (
	"context"
	"strconv"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee14c"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/objective"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const (
	// FriendGiftSentKind is emitted by socialgift when a player sends a gift.
	FriendGiftSentKind = "FRIEND_GIFT_SENT"
)

var ragnarokPVPDomains = []string{"top_floor", "one_on_one"}

// hydrateMissions fills missions 2..8 from authoritative occurrence-window
// facts, spends, and gains (mission 1 is recorded by MissionChat MID 2935).
// Already-claimed thresholds are subtracted via state.MissionOffsets.
func (c *Child) hydrateMissions(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time, state *d.State) error {
	from := occurrence.StartsAt.UTC()
	to := at.UTC()
	if !occurrence.EndsAt.IsZero() && to.After(occurrence.EndsAt.UTC()) {
		to = occurrence.EndsAt.UTC()
	}
	if !to.After(from) {
		return nil
	}
	apply := func(missionID int64, liveTotal int64) {
		key := strconv.FormatInt(missionID, 10)
		net := liveTotal - state.MissionOffsets[key]
		if net < 0 {
			net = 0
		}
		if net > state.MissionCounts[key] {
			state.MissionCounts[key] = net
		}
	}
	if c.Facts != nil {
		// Mission 2: Gift friends %s times
		if gifts, err := c.Facts.SumFactDeltaTx(ctx, q, playerID, FriendGiftSentKind, from, to); err != nil {
			return err
		} else {
			apply(2, gifts)
		}
		// Mission 4: Pass %s times elite Campaign
		if elite, err := c.Facts.SumFactDeltaTx(ctx, q, playerID, "CAMPAIGN_SUPER_WIN", from, to); err != nil {
			return err
		} else {
			apply(4, elite)
		}
		// Mission 5: Challenge %s times in the top floor or 1 on 1
		if pvp, err := c.Facts.SumFactDeltaByDomainsTx(ctx, q, playerID, objective.PVPFightKind, ragnarokPVPDomains, from, to); err != nil {
			return err
		} else {
			apply(5, pvp)
		}
	}
	if c.Spends != nil {
		// Mission 3: Consume %s Stamina
		if stamina, err := c.Spends.SpendWindowTx(ctx, q, playerID, appevents.TemporalSpendResource("energy"), from, to); err != nil {
			return err
		} else {
			apply(3, stamina)
		}
		// Mission 6: Consume %s diamonds
		if diamonds, err := c.Spends.SpendWindowTx(ctx, q, playerID, appevents.ScalarSpendResource("crystal"), from, to); err != nil {
			return err
		} else {
			apply(6, diamonds)
		}
	}
	if c.Gains != nil {
		// Mission 7: Obtain %s scrolls
		if c.Content != nil {
			if scrolls, err := c.scrollGains(ctx, q, playerID, "", from, to); err != nil {
				return err
			} else {
				apply(7, scrolls)
			}
		}
		// Mission 8: Obtain %s diamonds
		if diamonds, err := c.Gains.GainWindowTx(ctx, q, playerID, appevents.ScalarGainResource("crystal"), from, to); err != nil {
			return err
		} else {
			apply(8, diamonds)
		}
	}
	return nil
}

func (c *Child) scrollGains(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, revision string, from, to time.Time) (int64, error) {
	if revision == "" {
		var err error
		revision, err = c.Content.ActiveRevision(ctx, q)
		if err != nil {
			return 0, err
		}
	}
	if revision == "" {
		return 0, nil
	}
	pieces, err := c.Content.HeroPieceMappingsTx(ctx, q, revision)
	if err != nil {
		return 0, err
	}
	resources := make([]string, 0, len(pieces))
	for _, piece := range pieces {
		if piece.ItemID > 0 {
			resources = append(resources, appevents.ItemGainResource(piece.ItemID))
		}
	}
	if len(resources) == 0 {
		return 0, nil
	}
	return c.Gains.GainResourcesWindowTx(ctx, q, playerID, resources, from, to)
}

func (c *Child) debitItem(ctx context.Context, scope appevents.MutationScope, itemID, amount int64) error {
	cost := appi5.MaterialCost{Stacks: []appi5.StackMaterialCost{{ItemID: itemID, Amount: amount}}}
	_, err := c.Costs.DebitMaterialCostTx(ctx, scope.Tx, scope.Actor.PlayerID, cost, scope.GrantOperation)
	return err
}
