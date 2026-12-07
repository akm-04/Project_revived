// Package wavee8e applies Wave E8E's four threshold windows on the shared event
// foundation: 1140 Training Battle, 1146 Skin-Warm-Up Event 2, 1164 Anniversary
// Voice Actor Warm-Up and 1197 Training Battle (Rerun). Each child serves exact
// MID 229 details from indexed reads and owns its MID 231 claim arm. It keeps no
// state table: mission awards are rows of the shared player_event_claims ledger,
// and battle/campaign progress is the append-only event_player_facts read.
package wavee8e

import (
	"context"
	"fmt"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/character"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee8e"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/objective"
	"gxb.local/backend/v2/internal/foundation/payload"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// Claims is the shared claim ledger: the bounded player page for details, the
// full-key reservation 1164's participation row needs and the server-wide count
// 1146 displays.
type Claims interface {
	ClaimsForPlayerTx(context.Context, tx.Queryer, int64, int64, int) ([]appevents.Claim, error)
	ClaimTx(context.Context, tx.Queryer, int64, int64, int64, string) (*appevents.Claim, error)
	InsertClaimTx(context.Context, tx.Tx, appevents.Claim) (appevents.Claim, bool, error)
	CountOccurrenceTierPlayersTx(context.Context, tx.Queryer, int64, string, []int64) (int64, error)
}

// Gifts expands one gift row of the caller-pinned content revision.
type Gifts interface {
	GiftTxAtRevision(context.Context, tx.Queryer, string, int64) ([]events.RewardLine, bool, error)
}

// Heroes reads the player's bounded roster the partner state missions use and
// the server-wide count of that partner's owners 1140/1197 display.
type Heroes interface {
	ListHeroesTx(context.Context, tx.Queryer, identity.PlayerID) ([]character.Hero, error)
	CountOriginOwnersOnServerTx(context.Context, tx.Queryer, int64, int64) (int64, error)
}

// Child is one Wave E8E activity.
type Child struct {
	ActivityID   int64
	Claims       Claims
	Heroes       Heroes
	Facts        appevents.FactReads
	Gifts        Gifts
	Entitlements appevents.Entitlements
}

func (c Child) detailsReady() bool {
	if c.Claims == nil || c.ActivityID == 0 {
		return false
	}
	if c.ActivityID == d.CvWarmupActivityID {
		return true
	}
	return d.PartnerID(c.ActivityID) == 0 || c.Heroes != nil
}

func (c Child) claimReady() bool {
	if !c.detailsReady() {
		return false
	}
	if c.ActivityID == d.CvWarmupActivityID {
		return true
	}
	return c.Gifts != nil && c.Entitlements.Claims != nil && c.Entitlements.Grant.Grants != nil
}

// DetailsTx builds the MID 229 object from indexed reads. It never writes and
// never advances shared state.
func (c Child) DetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	return c.ExactDetailsTx(ctx, q, playerID, occurrence, appevents.DefinitionRecord{}, at)
}

// ExactDetailsTx is the pinned-catalogue arm: the directory serves it only
// after ExactDefinitionTx has proved the occurrence's exact revision and content
// pin. The projection itself is the same indexed read.
func (c Child) ExactDetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, _ appevents.DefinitionRecord, at time.Time) (map[string]any, error) {
	if !c.detailsReady() || q == nil || !playerID.Valid() || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != c.ActivityID {
		return nil, appevents.ErrUnavailable
	}
	facts, err := c.readFacts(ctx, q, playerID, occurrence, at)
	if err != nil {
		return nil, err
	}
	return d.Details(c.ActivityID, facts)
}

// readFacts is the one projection of all four windows: the claim ledger, the
// shared fact bridge and the partner hero row.
func (c Child) readFacts(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (d.Facts, error) {
	claims, err := c.Claims.ClaimsForPlayerTx(ctx, q, int64(playerID), occurrence.ID, appevents.MaxClaimsLimit)
	if err != nil {
		return d.Facts{}, err
	}
	facts := d.Facts{Claimed: claimTiers(claims)}
	if c.ActivityID == d.CvWarmupActivityID {
		facts.ShareClaimed = hasTier(claims, d.ShareRowID)
		return facts, nil
	}
	if c.ActivityID == d.SkinWarmup2ActivityID {
		facts.ServerCount, err = c.Claims.CountOccurrenceTierPlayersTx(ctx, q, occurrence.ID,
			appevents.PermanentPeriod(), d.PersonalClaimTiers(c.ActivityID))
		if err != nil {
			return d.Facts{}, err
		}
		if facts.FactionPVPBattles, err = c.countFacts(ctx, q, playerID, objective.ScopedKind(objective.PVPFightFactionKind, d.SkinWarmup2FactionID), occurrence, at); err != nil {
			return d.Facts{}, err
		}
		if facts.FactionCampaignWins, err = c.countFacts(ctx, q, playerID, objective.ScopedKind(objective.CampaignWinFactionKind, d.SkinWarmup2FactionID), occurrence, at); err != nil {
			return d.Facts{}, err
		}
	}
	partnerID := d.PartnerID(c.ActivityID)
	if partnerID == 0 {
		return facts, nil
	}
	heroes, err := c.Heroes.ListHeroesTx(ctx, q, playerID)
	if err != nil {
		return d.Facts{}, err
	}
	for _, hero := range heroes {
		// The configured partner is a client table id. Instance PartnerID changes
		// through awakening while OriginTableID keeps the base identity.
		if hero.OriginTableID != partnerID {
			continue
		}
		facts.HasPartner = true
		facts.PartnerStar = maximum(facts.PartnerStar, hero.Star)
		facts.PartnerLevel = maximum(facts.PartnerLevel, hero.Level)
		facts.PartnerColor = maximum(facts.PartnerColor, hero.Color)
	}
	facts.ServerCount, err = c.Heroes.CountOriginOwnersOnServerTx(ctx, q, occurrence.LogicalServerID, partnerID)
	if err != nil {
		return d.Facts{}, err
	}
	if facts.PartnerPVPBattles, err = c.countFacts(ctx, q, playerID, objective.ScopedKind(objective.PVPFightPartnerKind, partnerID), occurrence, at); err != nil {
		return d.Facts{}, err
	}
	if facts.PartnerCampaignWins, err = c.countFacts(ctx, q, playerID, objective.ScopedKind(objective.CampaignWinPartnerKind, partnerID), occurrence, at); err != nil {
		return d.Facts{}, err
	}
	if c.ActivityID == d.Training2ActivityID {
		if facts.PartnerPromotions, err = c.countFacts(ctx, q, playerID, objective.ScopedKind(objective.PromotedPartnerKind, partnerID), occurrence, at); err != nil {
			return d.Facts{}, err
		}
	}
	return facts, nil
}

// countFacts reads one occurrence-windowed scoped counter. Without the shared
// fact bridge the counter stays unknown-zero, exactly as before the producers.
func (c Child) countFacts(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, kind string, occurrence events.Occurrence, at time.Time) (int64, error) {
	if c.Facts == nil {
		return 0, nil
	}
	from := occurrence.StartsAt.UTC()
	to := at.UTC()
	if occurrence.EndsAt != nil && occurrence.EndsAt.Before(to) {
		to = occurrence.EndsAt.UTC()
	}
	if !to.After(from) {
		return 0, nil
	}
	return c.Facts.CountFactsTx(ctx, q, playerID, kind, from, to)
}

// ClaimRewardTx serves the MID 231 arm. The client sends award_id for the
// training and skin windows and no award_id for 1164's share row.
func (c Child) ClaimRewardTx(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest) (appevents.ClaimResult, error) {
	if !c.claimReady() || scope.Tx == nil || request.ActivityID != c.ActivityID {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	at := scope.TimedOperation.DecisionAt()
	if at.IsZero() || scope.Occurrence.State(at) != events.PhaseRunning {
		return appevents.ClaimResult{}, appevents.ErrClaimRejected
	}
	if c.ActivityID == d.CvWarmupActivityID {
		if request.HasAward || request.AwardID != 0 || request.Choice != 0 || request.SubAwardID != 0 || len(request.ChoiceIDs) != 0 {
			return appevents.ClaimResult{}, appevents.ErrClaimMalformed
		}
		return c.claimShare(ctx, scope, at)
	}
	if !request.HasAward || request.AwardID <= 0 || request.Choice != 0 || request.SubAwardID != 0 || len(request.ChoiceIDs) != 0 {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	mission, found := d.MissionOf(c.ActivityID, request.AwardID)
	if !found {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	if mission.GiftID <= 0 {
		return appevents.ClaimResult{}, refused("the mission has no award")
	}
	// Eligibility runs inside the reservation callback: an existing entitlement
	// must answer its stored awards before this gate, and a losing inserter must
	// never evaluate it. A fresh operation that hits an existing entitlement
	// therefore replays the complete projection instead of a 409.
	result, err := c.Entitlements.ClaimTx(ctx, scope, appevents.Entitlement{
		RowID: mission.ID, Period: appevents.PermanentPeriod(), Choice: 1,
	}, func(ctx context.Context, read appevents.RewardReadScope) ([]events.RewardLine, error) {
		facts, err := c.readFacts(ctx, read.Query, read.Actor.PlayerID, read.Occurrence, read.DecisionAt)
		if err != nil {
			return nil, err
		}
		if _, err := d.Claimable(c.ActivityID, mission.ID, facts); err != nil {
			return nil, refused("the mission is not complete")
		}
		return c.giftLines(ctx, read, mission.GiftID)
	})
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	facts, err := c.readFacts(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence, at)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	base, err := d.BaseInfo(c.ActivityID, facts)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	return appevents.ClaimResult{Awards: result.Awards, BaseInfo: base}, nil
}

// claimShare records 1164's one participation row. Its activity row has no gift
// (activity.lua 1164 gift column "0") and the window only reads the refreshed
// base_info back (Activity1164.lua:98-102), so the operation grants no award.
func (c Child) claimShare(ctx context.Context, scope appevents.MutationScope, at time.Time) (appevents.ClaimResult, error) {
	playerID := int64(scope.Actor.PlayerID)
	occurrenceID := scope.Occurrence.ID
	stored, err := c.Claims.ClaimTx(ctx, scope.Tx, playerID, occurrenceID, d.ShareRowID, appevents.PermanentPeriod())
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	if stored != nil {
		awards, err := storedAwards(*stored)
		if err != nil {
			return appevents.ClaimResult{}, err
		}
		base, err := d.BaseInfo(c.ActivityID, d.Facts{ShareClaimed: true})
		if err != nil {
			return appevents.ClaimResult{}, err
		}
		return appevents.ClaimResult{Awards: awards, BaseInfo: base}, nil
	}
	body, version, err := payload.Encode(map[string]any{"awards": []map[string]any{}})
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	period := appevents.PermanentPeriod()
	claim := appevents.Claim{
		PlayerID: playerID, OccurrenceID: occurrenceID, Tier: d.ShareRowID,
		Period: period, Choice: 1, ClaimedAt: at.UTC(),
		GrantReceipt:   fmt.Sprintf("events:v2:%d:%d:%d:%d:%s", occurrenceID, playerID, d.ShareRowID, len(period), period),
		AwardBody:      body,
		PayloadVersion: version,
	}
	if _, _, err := c.Claims.InsertClaimTx(ctx, scope.Tx, claim); err != nil {
		return appevents.ClaimResult{}, err
	}
	base, err := d.BaseInfo(c.ActivityID, d.Facts{ShareClaimed: true})
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	return appevents.ClaimResult{Awards: []map[string]any{}, BaseInfo: base}, nil
}

// CheckCatalogueTx is the pinned-readiness gate: every claimable gift of the
// window must expand from the caller's exact content revision. 1164 grants no
// gift, so it only requires a valid revision.
func (c Child) CheckCatalogueTx(ctx context.Context, q tx.Queryer, activityID int64, revision string) error {
	if c.Gifts == nil || q == nil || activityID != c.ActivityID || revision == "" {
		return appevents.ErrCatalogueMissing
	}
	for _, giftID := range d.GiftIDs(activityID) {
		lines, expanded, err := c.Gifts.GiftTxAtRevision(ctx, q, revision, giftID)
		if err != nil {
			return err
		}
		if !expanded || len(lines) == 0 {
			return appevents.ErrCatalogueMissing
		}
	}
	return nil
}

func (c Child) giftLines(ctx context.Context, read appevents.RewardReadScope, giftID int64) ([]events.RewardLine, error) {
	lines, expanded, err := c.Gifts.GiftTxAtRevision(ctx, read.Query, read.ContentRevision, giftID)
	if err != nil {
		return nil, err
	}
	if !expanded || len(lines) == 0 {
		return nil, appevents.ErrClaimRejected
	}
	return lines, nil
}

// SettleMinigameTx settles nothing: an unclaimed mission gift expires with the
// occurrence and is never mailed.
func (c Child) SettleMinigameTx(ctx context.Context, t tx.Tx, occurrence events.Occurrence, at time.Time) error {
	if !c.detailsReady() || t == nil || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != c.ActivityID {
		return appevents.ErrUnavailable
	}
	return nil
}

// PurgeMinigameTx deletes nothing: the children keep no state of their own.
func (Child) PurgeMinigameTx(context.Context, tx.Tx, time.Time, int) (int64, error) {
	return 0, nil
}

// AllowsNoAwardClaim reports the stock MID 231 shape: only 1164 calls
// getActivityReward with no award id (Activity1164.lua:92).
func (c Child) AllowsNoAwardClaim() bool { return c.ActivityID == d.CvWarmupActivityID }

// Module is one activity's entry in the composition root's module list.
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

func claimTiers(claims []appevents.Claim) []int64 {
	tiers := make([]int64, 0, len(claims))
	for _, claim := range claims {
		if claim.Period != appevents.PermanentPeriod() {
			continue
		}
		tiers = append(tiers, claim.Tier)
	}
	return tiers
}

func hasTier(claims []appevents.Claim, tier int64) bool {
	for _, claim := range claims {
		if claim.Tier == tier && claim.Period == appevents.PermanentPeriod() {
			return true
		}
	}
	return false
}

func storedAwards(claim appevents.Claim) ([]map[string]any, error) {
	var reply struct {
		Awards []map[string]any `json:"awards"`
	}
	if err := payload.Decode("player_event_claims", claim.PayloadVersion, claim.AwardBody, &reply); err != nil {
		return nil, err
	}
	if reply.Awards == nil {
		reply.Awards = []map[string]any{}
	}
	return reply.Awards, nil
}

func maximum(current, candidate int64) int64 {
	if candidate > current {
		return candidate
	}
	return current
}

func refused(reason string) error {
	return fmt.Errorf("%w: %s", appevents.ErrClaimRejected, reason)
}

var (
	_ appevents.ActivityDetailBuilder      = Child{}
	_ appevents.ExactActivityDetailBuilder = Child{}
	_ appevents.MinigameChild              = Child{}
	_ appevents.TransactionalClaims        = Child{}
	_ appevents.TransactionalDailyClaims   = Child{}
	_ appevents.CatalogueReadiness         = Child{}
)
