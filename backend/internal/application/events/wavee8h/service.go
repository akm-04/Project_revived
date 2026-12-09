// Package wavee8h applies event 1178, the Returning Player Event, on the
// shared event foundation. MID 234 details and MID 231 claims read the mission
// table of ActivityRecallWindow.lua; MID 2730 records the returning player's
// confirmed summoner through the socialrecall owner. Only the summoned-friend
// missions have a producer in this bridge.
package wavee8h

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/application/socialrecall"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee8h"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/logicalserver"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const (
	recallAction = "recall_bind"
	recallSchema = "gxb.events.wavee8h.recall_bind.v1"
	// recallListLimit bounds one player's summoned-friend projection.
	recallListLimit = 512
)

// Claims reads the shared claim ledger rows of one occurrence.
type Claims interface {
	ClaimsForPlayerTx(context.Context, tx.Queryer, int64, int64, int) ([]appevents.Claim, error)
}

// Gifts expands one gift row of the caller-pinned content revision.
type Gifts interface {
	GiftTxAtRevision(context.Context, tx.Queryer, string, int64) ([]events.RewardLine, bool, error)
}

// Names resolves the display names the recalled-friend missions show.
type Names interface {
	PlayerNamesTx(context.Context, tx.Queryer, []int64) (map[int64]string, error)
}

// Child is event 1178's module.
type Child struct {
	ActivityID   int64
	Claims       Claims
	Gifts        Gifts
	Recalls      socialrecall.ReturningReader
	Bindings     socialrecall.ReturningBinder
	Names        Names
	Entitlements appevents.Entitlements
	Mutations    *appevents.MutationRunner
}

func (c *Child) detailsReady() bool {
	return c != nil && c.ActivityID == d.ActivityID && c.Claims != nil && c.Recalls != nil && c.Names != nil
}

func (c *Child) claimReady() bool {
	return c.detailsReady() && c.Gifts != nil && c.Entitlements.Claims != nil && c.Entitlements.Grant.Grants != nil
}

func (c *Child) mutationReady() bool {
	return c != nil && c.ActivityID == d.ActivityID && c.Mutations != nil && c.Bindings.Players != nil && c.Bindings.Directory != nil && c.Bindings.Owner != nil
}

// DetailsTx builds the MID 229/234 object from indexed reads only.
func (c *Child) DetailsTx(ctx context.Context, query tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	if !c.detailsReady() || query == nil || !playerID.Valid() || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != c.ActivityID {
		return nil, appevents.ErrUnavailable
	}
	state, err := c.state(ctx, query, playerID, occurrence, at)
	if err != nil {
		return nil, err
	}
	claims, err := c.Claims.ClaimsForPlayerTx(ctx, query, int64(playerID), occurrence.ID, appevents.MaxClaimsLimit)
	if err != nil {
		return nil, err
	}
	return d.Details(state, claimedMissions(claims)), nil
}

// ExactDetailsTx pins the details projection to the occurrence's exact
// definition revision and content.
func (c *Child) ExactDetailsTx(ctx context.Context, query tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, definition appevents.DefinitionRecord, at time.Time) (map[string]any, error) {
	if definition.ContentRevision == "" {
		return nil, appevents.ErrCatalogueMissing
	}
	if err := c.CheckCatalogueTx(ctx, query, occurrence.ActivityID, definition.ContentRevision); err != nil {
		return nil, err
	}
	return c.DetailsTx(ctx, query, playerID, occurrence, at)
}

// state reads the socialrecall projection and resolves the recalled names.
func (c *Child) state(ctx context.Context, query tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (d.RecallState, error) {
	server := identity.LogicalServerID(occurrence.LogicalServerID)
	if !server.Valid() || logicalserver.PlayerRegion(playerID) != server {
		return d.RecallState{}, appevents.ErrUnavailable
	}
	from, to := occurrenceWindow(occurrence, at)
	projection, err := c.Recalls.ReadReturningProjectionTx(ctx, query, playerID, server, from, to, recallListLimit)
	if err != nil {
		return d.RecallState{}, err
	}
	state := d.RecallState{SummonedFriends: int64(len(projection.Summoned))}
	if projection.LastRecall != nil {
		state.RecallTime = projection.LastRecall.CompletedAt.Unix()
		state.RecalledPlayer = int64(projection.LastRecall.PlayerID)
	}
	if len(projection.Summoned) == 0 {
		return state, nil
	}
	ids := make([]int64, 0, len(projection.Summoned))
	for _, target := range projection.Summoned {
		ids = append(ids, int64(target))
	}
	names, err := c.Names.PlayerNamesTx(ctx, query, ids)
	if err != nil {
		return d.RecallState{}, err
	}
	for _, target := range projection.Summoned {
		if name, found := names[int64(target)]; found && name != "" && len(state.PlayerNames) < d.PlayerNameLimit {
			state.PlayerNames = append(state.PlayerNames, name)
		}
	}
	return state, nil
}

// occurrenceWindow clips the occurrence's own run to the decision instant.
func occurrenceWindow(occurrence events.Occurrence, at time.Time) (time.Time, time.Time) {
	from := occurrence.StartsAt.UTC()
	to := at.UTC()
	if occurrence.EndsAt != nil && occurrence.EndsAt.Before(to) {
		to = occurrence.EndsAt.UTC()
	}
	return from, to
}

// ClaimRewardTx grants one summoned-friend mission inside the shared
// MutationRunner transaction. The reservation runs first, so a stored receipt
// or entitlement answers a post-end replay before the fresh-claim gate runs.
func (c *Child) ClaimRewardTx(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest) (appevents.ClaimResult, error) {
	if !c.claimReady() || scope.Tx == nil || request.ActivityID != c.ActivityID || scope.Occurrence.ID <= 0 {
		return appevents.ClaimResult{}, appevents.ErrUnavailable
	}
	if !request.HasAward || request.Choice != 0 || len(request.ChoiceIDs) > 0 {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	row, found := d.MissionOf(request.AwardID)
	if !found {
		return appevents.ClaimResult{}, refused("the mission does not exist")
	}
	result, err := c.Entitlements.ClaimTx(ctx, scope,
		appevents.Entitlement{RowID: row.ID, Period: appevents.PermanentPeriod(), Choice: 1},
		func(ctx context.Context, read appevents.RewardReadScope) ([]events.RewardLine, error) {
			if !read.Occurrence.Active(read.DecisionAt) {
				return nil, refused("the activity is not running")
			}
			state, err := c.state(ctx, read.Query, read.Actor.PlayerID, read.Occurrence, read.DecisionAt)
			if err != nil {
				return nil, err
			}
			if err := d.ClaimAllowed(row, state); err != nil {
				return nil, refused(err.Error())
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
	state, err := c.state(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence, scope.TimedOperation.DecisionAt())
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	claims, err := c.Claims.ClaimsForPlayerTx(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID, appevents.MaxClaimsLimit)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	return appevents.ClaimResult{Awards: result.Awards, BaseInfo: d.Details(state, claimedMissions(claims))}, nil
}

// ConfirmRecall serves MID 2730: the returning player names the summoner who
// brought them back. The receipt runtime answers a replay before this body runs.
func (c *Child) ConfirmRecall(ctx context.Context, actor identity.ActorContext, summonerPlayerID int64, current operation.Context) (map[string]any, error) {
	if !c.mutationReady() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() || summonerPlayerID <= 0 {
		return nil, appevents.ErrClaimMalformed
	}
	summoner := identity.PlayerID(summonerPlayerID)
	if !summoner.Valid() || logicalserver.PlayerRegion(summoner) != actor.LogicalServerID {
		return nil, appevents.ErrClaimMalformed
	}
	parameters, err := json.Marshal(map[string]any{"recalled_player": summonerPlayerID})
	if err != nil {
		return nil, err
	}
	return c.run(ctx, actor, current, recallSchema, parameters, func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
		at := scope.TimedOperation.DecisionAt()
		if !scope.Occurrence.Active(at) {
			return nil, refused("the activity is not running")
		}
		from, _ := occurrenceWindow(scope.Occurrence, at)
		// The stored task row keeps the socialrecall owner's canonical policy
		// version: MID 194's award evaluation rejects any other version.
		err := c.Bindings.BindTx(ctx, scope.Tx, actor.PlayerID, summoner, actor.LogicalServerID, from, at, scope.ContentRevision, socialrecall.RecallPolicyVersion, scope.TimedOperation.Operation().ID)
		if errors.Is(err, socialrecall.ErrReturningRefused) || errors.Is(err, socialrecall.ErrReturningIneligible) {
			return nil, refused(err.Error())
		}
		if err != nil {
			return nil, err
		}
		return json.Marshal(map[string]any{})
	})
}

// CheckCatalogueTx is the pinned-catalogue gate: every mission gift must
// expand from the caller's exact content revision.
func (c *Child) CheckCatalogueTx(ctx context.Context, query tx.Queryer, activityID int64, revision string) error {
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
	return nil
}

func (c *Child) run(ctx context.Context, actor identity.ActorContext, current operation.Context, schema string, parameters json.RawMessage, body appevents.MutationBody) (map[string]any, error) {
	raw, err := c.Mutations.Run(ctx, actor, current, appevents.MutationRequest{
		ActivityID: c.ActivityID, Action: recallAction, Parameters: parameters, ResultSchema: schema, PolicyVersion: d.PolicyID,
	}, body)
	if err != nil {
		return nil, err
	}
	var reply map[string]any
	if err := json.Unmarshal(raw, &reply); err != nil {
		return nil, err
	}
	return reply, nil
}

// SettleMinigameTx settles nothing: every award is a per-player claim.
func (Child) SettleMinigameTx(context.Context, tx.Tx, events.Occurrence, time.Time) error {
	return nil
}

// PurgeMinigameTx deletes nothing: the activity keeps no state of its own.
func (Child) PurgeMinigameTx(context.Context, tx.Tx, time.Time, int) (int64, error) {
	return 0, nil
}

// Module is event 1178's EA-17 registration.
func Module(child *Child) appevents.Module {
	return appevents.Module{
		ActivityID: child.ActivityID, Archetype: events.ArchetypeMinigame,
		Details: child, Minigame: child, TransactionalClaims: child, Catalogue: child,
	}
}

func claimedMissions(claims []appevents.Claim) map[int64]bool {
	out := make(map[int64]bool, len(claims))
	for _, claim := range claims {
		if claim.Period == appevents.PermanentPeriod() && claim.Tier >= 1 && claim.Tier <= 27 {
			out[claim.Tier] = true
		}
	}
	return out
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
