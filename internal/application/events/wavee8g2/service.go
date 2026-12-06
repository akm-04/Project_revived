// Package wavee8g2 applies event 1179 New Year Twenty-Four Trials on the
// shared event foundation. MID 229 details, the pinned catalogue gate and the
// MID 231 claim all read one rule table: the nine cumulative objective
// producers (fact, spend and gain read ports), the shared player_event_claims
// ledger and the shared entitlement grant. The activity keeps no state table
// of its own.
package wavee8g2

import (
	"context"
	"errors"
	"fmt"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/character"
	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee8g2"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/objective"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// Claims reads the shared claim ledger rows of one occurrence.
type Claims interface {
	ClaimsForPlayerTx(context.Context, tx.Queryer, int64, int64, int) ([]appevents.Claim, error)
}

// Gifts expands one gift row of the caller-pinned content revision.
type Gifts interface {
	GiftTxAtRevision(context.Context, tx.Queryer, string, int64) ([]events.RewardLine, bool, error)
}

// Content resolves the hero scroll item set the gain mission sums.
type Content interface {
	ActiveRevision(context.Context, tx.Queryer) (string, error)
	HeroPieceMappingsTx(context.Context, tx.Queryer, string) ([]character.HeroPieceMapping, error)
}

// RevisionRewards checks reward lines against the caller's exact pinned content revision.
type RevisionRewards interface {
	CheckRewardsTxAtRevision(context.Context, tx.Queryer, string, []events.RewardLine) error
}

// Child is event 1179's module: exact MID 229 details, the MID 231
// transactional claim and the pinned catalogue gate.
type Child struct {
	ActivityID   int64
	Claims       Claims
	Gifts        Gifts
	Facts        appevents.FactReads
	Spends       appevents.SpendReads
	Gains        appevents.GainReads
	Content      Content
	Rewards      RevisionRewards
	Entitlements appevents.Entitlements
}

// pvpWinDomains are the two lobby modes mission 3 and 21 name ("TF or 1on1");
// arena wins of the same fact kind do not count.
var pvpWinDomains = []string{"top-floor", "one-on-one"}

func (c Child) ready() bool {
	return c.ActivityID == d.ActivityID && c.Claims != nil && c.Gifts != nil && c.Facts != nil &&
		c.Spends != nil && c.Gains != nil && c.Content != nil && c.Entitlements.Claims != nil
}

func (c Child) claimReady() bool {
	return c.ready() && c.Entitlements.Grant.Grants != nil
}

// DetailsTx delegates to the exact builder. The directory serves ExactDetailsTx
// for a module that implements it; this arm exists for direct unit callers.
func (c Child) DetailsTx(ctx context.Context, query tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	return c.ExactDetailsTx(ctx, query, playerID, occurrence, appevents.DefinitionRecord{}, at)
}

// ExactDetailsTx builds the MID 229 object from indexed reads only. It never
// writes and never advances shared state.
func (c Child) ExactDetailsTx(ctx context.Context, query tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, definition appevents.DefinitionRecord, at time.Time) (map[string]any, error) {
	if !c.ready() || query == nil || !playerID.Valid() || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != c.ActivityID {
		return nil, appevents.ErrUnavailable
	}
	claims, err := c.Claims.ClaimsForPlayerTx(ctx, query, int64(playerID), occurrence.ID, appevents.MaxClaimsLimit)
	if err != nil {
		return nil, err
	}
	counts, err := c.counts(ctx, query, playerID, occurrence, definition.ContentRevision, at)
	if err != nil {
		return nil, err
	}
	return d.Details(counts, claimedMissions(claims))
}

// counts reads the nine cumulative producers once over the occurrence window.
func (c Child) counts(ctx context.Context, query tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, revision string, at time.Time) (d.Counts, error) {
	from, to := eventWindow(occurrence, at)
	if !to.After(from) {
		return d.Counts{}, nil
	}
	var out d.Counts
	var err error
	if out.StaminaSpent, err = c.Spends.SpendWindowTx(ctx, query, playerID, appevents.TemporalSpendResource("energy"), from, to); err != nil {
		return d.Counts{}, err
	}
	if out.Voyages, err = c.Facts.SumFactDeltaTx(ctx, query, playerID, objective.VoyageFinishedKind, from, to); err != nil {
		return d.Counts{}, err
	}
	if out.PvPWins, err = c.Facts.SumFactDeltaByDomainsTx(ctx, query, playerID, objective.PVPWinKind, pvpWinDomains, from, to); err != nil {
		return d.Counts{}, err
	}
	if out.Enchants, err = c.Facts.SumFactDeltaTx(ctx, query, playerID, "EQUIPMENT_ENCHANTED", from, to); err != nil {
		return d.Counts{}, err
	}
	if out.Scrolls, err = c.scrolls(ctx, query, playerID, revision, from, to); err != nil {
		return d.Counts{}, err
	}
	if out.SkillPointsSpent, err = c.Spends.SpendWindowTx(ctx, query, playerID, appevents.TemporalSpendResource("skill_point"), from, to); err != nil {
		return d.Counts{}, err
	}
	if out.ChampionWins, err = c.Facts.SumFactDeltaTx(ctx, query, playerID, objective.ChampionStageClearKind, from, to); err != nil {
		return d.Counts{}, err
	}
	if out.DiamondsSpent, err = c.Spends.SpendWindowTx(ctx, query, playerID, appevents.ScalarSpendResource("crystal"), from, to); err != nil {
		return d.Counts{}, err
	}
	if out.Intimacy, err = c.Facts.SumFactDeltaTx(ctx, query, playerID, objective.IntimacyImprovedKind, from, to); err != nil {
		return d.Counts{}, err
	}
	return out, nil
}

// eventWindow clips the occurrence's own run to the decision instant.
func eventWindow(occurrence events.Occurrence, at time.Time) (time.Time, time.Time) {
	from := occurrence.StartsAt.UTC()
	to := at.UTC()
	if occurrence.EndsAt != nil && occurrence.EndsAt.Before(to) {
		to = occurrence.EndsAt.UTC()
	}
	return from, to
}

// scrolls sums every hero scroll the pinned content maps to a partner. This is
// the same mapping zhuge/missions.go and newopenservice/service.go copy; the
// shared gain-ledger contract exposes the read but not the content mapping.
func (c Child) scrolls(ctx context.Context, query tx.Queryer, playerID identity.PlayerID, revision string, from, to time.Time) (int64, error) {
	if revision == "" {
		var err error
		revision, err = c.Content.ActiveRevision(ctx, query)
		if err != nil {
			return 0, err
		}
	}
	if revision == "" {
		return 0, nil
	}
	pieces, err := c.Content.HeroPieceMappingsTx(ctx, query, revision)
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
	return c.Gains.GainResourcesWindowTx(ctx, query, playerID, resources, from, to)
}

// ClaimRewardTx grants one mission inside the shared MutationRunner transaction.
// The reservation comes first, so a stored receipt or entitlement answers a
// post-end replay before the fresh-claim lifecycle check runs.
func (c Child) ClaimRewardTx(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest) (appevents.ClaimResult, error) {
	if !c.claimReady() || scope.Tx == nil || request.ActivityID != c.ActivityID || scope.Occurrence.ID <= 0 {
		return appevents.ClaimResult{}, appevents.ErrUnavailable
	}
	if !request.HasAward || len(request.ChoiceIDs) > 0 {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	row, found := d.MissionOf(request.AwardID)
	if !found {
		return appevents.ClaimResult{}, refused("the mission does not exist")
	}
	choice, err := claimChoice(row, request.Choice)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	result, err := c.Entitlements.ClaimTx(ctx, scope,
		appevents.Entitlement{RowID: row.ID, Period: appevents.PermanentPeriod(), Choice: choice},
		func(ctx context.Context, read appevents.RewardReadScope) ([]events.RewardLine, error) {
			if !read.Occurrence.Active(read.DecisionAt) {
				return nil, refused("the activity is not running")
			}
			claims, err := c.Claims.ClaimsForPlayerTx(ctx, read.Query, int64(read.Actor.PlayerID), read.Occurrence.ID, appevents.MaxClaimsLimit)
			if err != nil {
				return nil, err
			}
			current := d.CurrentMission(claimedMissions(claims), row.ID)
			counts, err := c.counts(ctx, read.Query, read.Actor.PlayerID, read.Occurrence, read.ContentRevision, read.DecisionAt)
			if err != nil {
				return nil, err
			}
			if err := d.ClaimAllowed(row, current, d.CountFor(row, counts)); err != nil {
				return nil, refused(err.Error())
			}
			if row.ID == d.TotalMissions {
				itemID, ok := d.SkinItem(choice)
				if !ok {
					return nil, appevents.ErrClaimMalformed
				}
				return []events.RewardLine{{Kind: events.RewardKindItem, ItemID: itemID, Amount: 1}}, nil
			}
			lines, expanded, err := c.Gifts.GiftTxAtRevision(ctx, read.Query, read.ContentRevision, row.GiftID)
			if err != nil {
				return nil, err
			}
			if !expanded || len(lines) == 0 {
				return nil, appevents.ErrUnavailable
			}
			return lines, nil
		})
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	claims, err := c.Claims.ClaimsForPlayerTx(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID, appevents.MaxClaimsLimit)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	return appevents.ClaimResult{
		Awards:   result.Awards,
		BaseInfo: d.BaseInfo(d.CurrentMission(claimedMissions(claims), 0)),
	}, nil
}

// claimChoice maps the client request to the entitlement choice. Only the
// final mission carries a sub_award_id (the 1-based skin index).
func claimChoice(row d.Mission, requested int) (int, error) {
	if row.ID != d.TotalMissions {
		if requested != 0 {
			return 0, appevents.ErrClaimMalformed
		}
		return 1, nil
	}
	if _, ok := d.SkinItem(requested); !ok {
		return 0, appevents.ErrClaimMalformed
	}
	return requested, nil
}

// CheckCatalogueTx is the pinned-catalogue gate: every mission gift and every
// selectable final skin must expand from the caller's exact content revision.
func (c Child) CheckCatalogueTx(ctx context.Context, query tx.Queryer, activityID int64, revision string) error {
	if query == nil || activityID != c.ActivityID || revision == "" || c.Gifts == nil {
		return appevents.ErrCatalogueMissing
	}
	for _, giftID := range d.GiftIDs() {
		lines, found, err := c.Gifts.GiftTxAtRevision(ctx, query, revision, giftID)
		if err != nil {
			return err
		}
		if !found || len(lines) == 0 {
			return appevents.ErrCatalogueMissing
		}
	}
	if c.Rewards == nil {
		return appevents.ErrUnavailable
	}
	lines := make([]events.RewardLine, 0, len(d.SkinItems()))
	for _, itemID := range d.SkinItems() {
		lines = append(lines, events.RewardLine{Kind: events.RewardKindItem, ItemID: itemID, Amount: 1})
	}
	if err := c.Rewards.CheckRewardsTxAtRevision(ctx, query, revision, lines); err != nil {
		if errors.Is(err, economy.ErrUnknownResource) {
			return appevents.ErrCatalogueMissing
		}
		return err
	}
	return nil
}

// SettleMinigameTx settles nothing: every award is a per-player claim.
func (Child) SettleMinigameTx(context.Context, tx.Tx, events.Occurrence, time.Time) error {
	return nil
}

// PurgeMinigameTx deletes nothing: the activity keeps no state of its own.
func (Child) PurgeMinigameTx(context.Context, tx.Tx, time.Time, int) (int64, error) {
	return 0, nil
}

// Module is event 1179's EA-17 registration.
func Module(child Child) appevents.Module {
	return appevents.Module{
		ActivityID:          child.ActivityID,
		Archetype:           events.ArchetypeMinigame,
		Details:             child,
		Minigame:            child,
		TransactionalClaims: child,
		Catalogue:           child,
	}
}

func claimedMissions(claims []appevents.Claim) map[int64]bool {
	out := make(map[int64]bool, len(claims))
	for _, claim := range claims {
		if claim.Period == appevents.PermanentPeriod() && claim.Tier >= 1 && claim.Tier <= d.TotalMissions {
			out[claim.Tier] = true
		}
	}
	return out
}

func refused(reason string) error {
	return fmt.Errorf("%w: %s", appevents.ErrClaimRejected, reason)
}

var (
	_ appevents.ActivityDetailBuilder      = Child{}
	_ appevents.ExactActivityDetailBuilder = Child{}
	_ appevents.TransactionalClaims        = Child{}
	_ appevents.MinigameChild              = Child{}
	_ appevents.CatalogueReadiness         = Child{}
)
