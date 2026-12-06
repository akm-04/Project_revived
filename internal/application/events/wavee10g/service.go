// Package wavee10g applies the two anniversary jigsaw activities on the shared
// event foundation: 1064 (dedicated MIDs 1168/1169) and 1186 (1173/1174).
// Every mutation runs through the shared MutationRunner, MID 231 serves the six
// reward rows, and both windows keep their progress in the shared claim ledger.
// The wave adds no migration and no state table.
package wavee10g

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/character"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee10g"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/modes"
	"gxb.local/backend/v2/internal/domain/objective"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const (
	putAction = "put"
	putSchema = "gxb.events.wavee10g.put.v1"
)

// Claims reads the shared claim ledger rows of one occurrence.
type Claims interface {
	ClaimsForPlayerTx(context.Context, tx.Queryer, int64, int64, int) ([]appevents.Claim, error)
}

// Gifts expands one gift row of the caller-pinned content revision.
type Gifts interface {
	GiftTxAtRevision(context.Context, tx.Queryer, string, int64) ([]events.RewardLine, bool, error)
}

// Facts reads the append-only event fact ledger (PVP battles and medal days).
type Facts interface {
	SumFactDeltaTx(context.Context, tx.Queryer, identity.PlayerID, string, time.Time, time.Time) (int64, error)
}

// Spends reads the append-only spend ledger (diamond spends).
type Spends interface {
	SpendWindowTx(context.Context, tx.Queryer, identity.PlayerID, string, time.Time, time.Time) (int64, error)
}

// Gains reads the append-only gain ledger (pendants and hero scrolls).
type Gains interface {
	GainWindowTx(context.Context, tx.Queryer, identity.PlayerID, string, time.Time, time.Time) (int64, error)
	GainResourcesWindowTx(context.Context, tx.Queryer, identity.PlayerID, []string, time.Time, time.Time) (int64, error)
}

// Content resolves the hero scroll items the gain mission sums.
type Content interface {
	ActiveRevision(context.Context, tx.Queryer) (string, error)
	HeroPieceMappingsTx(context.Context, tx.Queryer, string) ([]character.HeroPieceMapping, error)
}

// Child is one jigsaw activity. Mutations is a pointer so composition can
// attach the shared runner after the module list exists.
type Child struct {
	ActivityID   int64
	Claims       Claims
	Gifts        Gifts
	Facts        Facts
	Spends       Spends
	Gains        Gains
	Content      Content
	Entitlements appevents.Entitlements
	Mutations    *appevents.MutationRunner
}

func (c *Child) detailsReady() bool {
	return c != nil && d.Known(c.ActivityID) && c.Claims != nil && c.Facts != nil &&
		c.Spends != nil && c.Gains != nil && c.Content != nil
}

func (c *Child) claimReady() bool {
	return c != nil && c.detailsReady() && c.Gifts != nil &&
		c.Entitlements.Claims != nil && c.Entitlements.Grant.Grants != nil
}

// DetailsTx builds the details object from indexed reads only.
func (c *Child) DetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	return c.ExactDetailsTx(ctx, q, playerID, occurrence, appevents.DefinitionRecord{}, at)
}

// ExactDetailsTx pins the projection to the occurrence's exact content
// revision and never writes.
func (c *Child) ExactDetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, definition appevents.DefinitionRecord, at time.Time) (map[string]any, error) {
	if !c.detailsReady() || q == nil || !playerID.Valid() || occurrence.ID <= 0 || at.IsZero() ||
		occurrence.ActivityID != c.ActivityID {
		return nil, appevents.ErrUnavailable
	}
	records, err := c.records(ctx, q, playerID, occurrence)
	if err != nil {
		return nil, err
	}
	counts, err := c.counts(ctx, q, playerID, occurrence, definition.ContentRevision, at)
	if err != nil {
		return nil, err
	}
	return d.Details(c.ActivityID, counts,
		d.PutPieces(records),
		d.ClaimedRewards(c.ActivityID, records, appevents.PermanentPeriod()))
}

// counts reads the five mission producers once over the occurrence window.
func (c *Child) counts(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, revision string, at time.Time) (d.Counts, error) {
	from, to := occurrenceWindow(occurrence, at)
	if !to.After(from) {
		return d.Counts{}, nil
	}
	var out d.Counts
	var err error
	if out.Pendants, err = c.pendants(ctx, q, playerID, from, to); err != nil {
		return d.Counts{}, err
	}
	if out.Scrolls, err = c.scrolls(ctx, q, playerID, revision, from, to); err != nil {
		return d.Counts{}, err
	}
	if out.PvPBattles, err = c.Facts.SumFactDeltaTx(ctx, q, playerID, objective.PVPFightKind, from, to); err != nil {
		return d.Counts{}, err
	}
	if out.MedalDays, err = c.medalDays(ctx, q, playerID, from, to); err != nil {
		return d.Counts{}, err
	}
	if out.DiamondSpent, err = c.Spends.SpendWindowTx(ctx, q, playerID, appevents.ScalarSpendResource("crystal"), from, to); err != nil {
		return d.Counts{}, err
	}
	return out, nil
}

// pendants counts the event pendant item ids that gained anything in [from, to).
func (c *Child) pendants(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, from, to time.Time) (int64, error) {
	distinct := int64(0)
	for _, itemID := range d.PendantItemIDs() {
		gained, err := c.Gains.GainWindowTx(ctx, q, playerID, appevents.ItemGainResource(itemID), from, to)
		if err != nil {
			return 0, err
		}
		if gained > 0 {
			distinct++
		}
	}
	return distinct, nil
}

// scrolls sums every hero scroll the pinned content maps to a partner.
func (c *Child) scrolls(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, revision string, from, to time.Time) (int64, error) {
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

// medalDays counts the game days in [from, to) that earned at least
// d.MedalThreshold daily activity medals.
func (c *Child) medalDays(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, from, to time.Time) (int64, error) {
	const boundedDays = 400
	days := int64(0)
	for day, scanned := modes.Day(from), 0; scanned < boundedDays; day, scanned = day+1, scanned+1 {
		dayStart := modes.DayBegins(day)
		if !dayStart.Before(to) {
			break
		}
		dayEnd := modes.DayBegins(day + 1)
		if dayStart.Before(from) {
			dayStart = from
		}
		if dayEnd.After(to) {
			dayEnd = to
		}
		if !dayEnd.After(dayStart) {
			continue
		}
		medals, err := c.Facts.SumFactDeltaTx(ctx, q, playerID, objective.DailyQuestMedalKind, dayStart, dayEnd)
		if err != nil {
			return 0, err
		}
		if medals >= d.MedalThreshold {
			days++
		}
	}
	return days, nil
}

func (c *Child) records(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence) ([]d.Record, error) {
	claims, err := c.Claims.ClaimsForPlayerTx(ctx, q, int64(playerID), occurrence.ID, appevents.MaxClaimsLimit)
	if err != nil {
		return nil, err
	}
	out := make([]d.Record, 0, len(claims))
	for _, claim := range claims {
		out = append(out, d.Record{Tier: claim.Tier, Period: claim.Period})
	}
	return out, nil
}

// CheckCatalogueTx is the pinned-catalogue gate: every reward gift must expand
// from the caller's exact content revision.
func (c *Child) CheckCatalogueTx(ctx context.Context, q tx.Queryer, activityID int64, revision string) error {
	if c == nil || q == nil || activityID != c.ActivityID || revision == "" || c.Gifts == nil {
		return appevents.ErrCatalogueMissing
	}
	for _, giftID := range d.GiftIDs(activityID) {
		lines, found, err := c.Gifts.GiftTxAtRevision(ctx, q, revision, giftID)
		if err != nil {
			return err
		}
		if !found || len(lines) == 0 {
			return appevents.ErrCatalogueMissing
		}
	}
	return nil
}

// Put places one piece through the shared MutationRunner. The runner answers an
// exact operation replay before any rule or ledger read runs.
func (c *Child) Put(ctx context.Context, actor identity.ActorContext, activityID, jigsawID int64, op operation.Context) (map[string]any, error) {
	if c == nil || activityID != c.ActivityID {
		return nil, appevents.ErrUnavailable
	}
	if _, found := d.MissionOf(jigsawID); !found {
		return nil, appevents.ErrClaimMalformed
	}
	if !c.claimReady() || c.Mutations == nil {
		return nil, appevents.ErrUnavailable
	}
	parameters, err := json.Marshal(putRequest{ActivityID: c.ActivityID, JigsawID: jigsawID})
	if err != nil {
		return nil, err
	}
	raw, err := c.Mutations.Run(ctx, actor, op, appevents.MutationRequest{
		ActivityID: c.ActivityID, Action: putAction, Parameters: parameters,
		ResultSchema: putSchema, PolicyVersion: d.PolicyID,
	}, func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
		return c.putBody(ctx, scope, jigsawID)
	})
	if err != nil {
		return nil, err
	}
	var reply map[string]any
	if err := json.Unmarshal(raw, &reply); err != nil {
		return nil, err
	}
	return reply, nil
}

type putRequest struct {
	ActivityID int64 `json:"activity_id"`
	JigsawID   int64 `json:"jigsaw_id"`
}

func (c *Child) putBody(ctx context.Context, scope appevents.MutationScope, jigsawID int64) (json.RawMessage, error) {
	at := scope.TimedOperation.DecisionAt()
	if at.IsZero() || !scope.Occurrence.Active(at) {
		return nil, refused("the activity is not running")
	}
	records, err := c.records(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence)
	if err != nil {
		return nil, err
	}
	putPieces := d.PutPieces(records)
	counts, err := c.counts(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence, scope.ContentRevision, at)
	if err != nil {
		return nil, err
	}
	mission, _ := d.MissionOf(jigsawID)
	if err := d.PutAllowed(jigsawID, putPieces[jigsawID], d.CountFor(mission, counts)); err != nil {
		return nil, ruleError(err)
	}
	_, inserted, err := c.Entitlements.Claims.InsertClaimTx(ctx, scope.Tx, appevents.Claim{
		PlayerID: int64(scope.Actor.PlayerID), OccurrenceID: scope.Occurrence.ID, Tier: jigsawID,
		Period: d.PutPeriod, Choice: 1, ClaimedAt: at.UTC(),
		GrantReceipt: putBusinessKey(scope, jigsawID),
	})
	if err != nil {
		return nil, err
	}
	if !inserted {
		return nil, refused("that piece was already placed")
	}
	putPieces[jigsawID] = true
	return json.Marshal(map[string]any{
		"can_award": d.CanAward(c.ActivityID, putPieces),
		"awards":    []map[string]any{},
	})
}

// ClaimRewardTx serves MID 231 for the six reward rows.
func (c *Child) ClaimRewardTx(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest) (appevents.ClaimResult, error) {
	if !c.claimReady() || scope.Tx == nil || scope.Occurrence.ID <= 0 || request.ActivityID != c.ActivityID {
		return appevents.ClaimResult{}, appevents.ErrUnavailable
	}
	if !request.HasAward || request.Choice != 0 || len(request.ChoiceIDs) != 0 {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	reward, found := d.RewardOf(c.ActivityID, request.AwardID)
	if !found {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	result, err := c.Entitlements.ClaimTx(ctx, scope,
		appevents.Entitlement{RowID: reward.ID, Period: appevents.PermanentPeriod(), Choice: 1},
		func(ctx context.Context, read appevents.RewardReadScope) ([]events.RewardLine, error) {
			if !read.Occurrence.Active(read.DecisionAt) {
				return nil, refused("the activity is not running")
			}
			records, err := c.records(ctx, read.Query, read.Actor.PlayerID, read.Occurrence)
			if err != nil {
				return nil, err
			}
			if !d.RewardUnlocked(reward, d.PutPieces(records)) {
				return nil, refused("the reward row is not complete")
			}
			lines, expanded, err := c.Gifts.GiftTxAtRevision(ctx, read.Query, read.ContentRevision, reward.GiftID)
			if err != nil {
				return nil, err
			}
			if !expanded || len(lines) == 0 {
				return nil, appevents.ErrCatalogueMissing
			}
			return lines, nil
		})
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	return appevents.ClaimResult{Awards: result.Awards}, nil
}

// SettleMinigameTx settles nothing: every award is a per-player claim.
func (*Child) SettleMinigameTx(context.Context, tx.Tx, events.Occurrence, time.Time) error {
	return nil
}

// PurgeMinigameTx deletes nothing: the windows keep no state table.
func (*Child) PurgeMinigameTx(context.Context, tx.Tx, time.Time, int) (int64, error) {
	return 0, nil
}

// Module is one activity's EA-17 registration.
func Module(child *Child) appevents.Module {
	return appevents.Module{
		ActivityID:          child.ActivityID,
		Archetype:           events.ArchetypeMinigame,
		Details:             child,
		Minigame:            child,
		TransactionalClaims: child,
		Catalogue:           child,
	}
}

// occurrenceWindow is [starts_at, min(at, ends_at)) for the ledger reads.
func occurrenceWindow(occurrence events.Occurrence, at time.Time) (time.Time, time.Time) {
	from := occurrence.StartsAt.UTC()
	to := at.UTC()
	if occurrence.EndsAt != nil && occurrence.EndsAt.Before(to) {
		to = occurrence.EndsAt.UTC()
	}
	return from, to
}

func putBusinessKey(scope appevents.MutationScope, jigsawID int64) string {
	return fmt.Sprintf("events:wavee10g:%d:%d:put:%d:%s", scope.Occurrence.ID,
		int64(scope.Actor.PlayerID), jigsawID, scope.TimedOperation.Operation().ID.String())
}

func ruleError(err error) error {
	switch {
	case errors.Is(err, d.ErrInvalid):
		return appevents.ErrClaimMalformed
	case errors.Is(err, d.ErrRefused):
		return fmt.Errorf("%w: %v", appevents.ErrClaimRejected, err)
	default:
		return err
	}
}

func refused(reason string) error {
	return fmt.Errorf("%w: %s", appevents.ErrClaimRejected, reason)
}

var (
	_ appevents.ActivityDetailBuilder      = (*Child)(nil)
	_ appevents.ExactActivityDetailBuilder = (*Child)(nil)
	_ appevents.TransactionalClaims        = (*Child)(nil)
	_ appevents.MinigameChild              = (*Child)(nil)
	_ appevents.CatalogueReadiness         = (*Child)(nil)
)
