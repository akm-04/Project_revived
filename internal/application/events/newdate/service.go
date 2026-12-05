// Package newdate applies the partner-dating seven-day login rules of events
// 1107 and 1126 (I11A_EVENTS_WAVE_E1_V1 section 2.3). It owns MID 229 details,
// the explicit award_id MID 231 claim, the SELECT_DATE_HERO / CHANGE_DATE_HERO
// commands and the settlement/purge arm, all through the shared MutationRunner,
// Entitlements/ChoiceGrant and MaterialSettler seams.
package newdate

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/newdate"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/modes"
	"gxb.local/backend/v2/internal/foundation/eventnewdate"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const (
	SelectAction = "select_date_hero"
	ChangeAction = "change_date_hero"
	baseSchema   = "gxb.events.newdate.base_info.v1"
)

// Store is the event 1107/1126 state port.
type Store interface {
	ReadNewDateStateTx(context.Context, tx.Queryer, identity.PlayerID, int64) (d.State, bool, error)
	LockNewDateStateTx(context.Context, tx.Tx, identity.PlayerID, int64, d.State, time.Time) (d.State, error)
	SaveNewDateStateTx(context.Context, tx.Tx, identity.PlayerID, int64, d.State, time.Time) error
	PurgeNewDateSettledTx(context.Context, tx.Tx, time.Time, int) (int64, error)
}

// Occurrences is the events owner reads and locks the child needs.
type Occurrences interface {
	ActiveOccurrenceTx(context.Context, tx.Queryer, int64, int64, time.Time) (*events.Occurrence, error)
	LockOccurrenceSharedTx(context.Context, tx.Tx, int64) (*events.Occurrence, error)
}

// Content reads the pinned immutable dating catalogue.
type Content interface {
	EventNewDateCatalogTx(context.Context, tx.Queryer, string) (eventnewdate.Catalog, error)
}

// SelectHeroRequest is the parsed SELECT_DATE_HERO / SELECT_DATE_HERO_2 request.
type SelectHeroRequest struct {
	ActivityID int64
	HeroID     int64
}

// Child is one dating activity's module: details, MID 231 claim, select and
// change commands and the settlement/purge arm. Mutations is a pointer so
// composition can attach the shared runner after the module list exists.
type Child struct {
	ActivityID   int64
	Store        Store
	Events       Occurrences
	Content      Content
	Entitlements appevents.Entitlements
	Costs        appi5.TxMaterialCostDebiter
	Mutations    *appevents.MutationRunner
}

func (c *Child) detailsReady() bool {
	return c != nil && c.ActivityID > 0 && c.Store != nil
}

func (c *Child) claimReady() bool {
	return c.detailsReady() && c.Content != nil && c.Entitlements.Claims != nil && c.Entitlements.Grant.Grants != nil
}

func (c *Child) selectReady() bool {
	return c.detailsReady() && c.Content != nil && c.Mutations != nil
}

func (c *Child) loadCatalog(ctx context.Context, q tx.Queryer, revision string) (eventnewdate.Catalog, error) {
	if c.Content == nil {
		return eventnewdate.Catalog{}, appevents.ErrUnavailable
	}
	catalog, err := c.Content.EventNewDateCatalogTx(ctx, q, revision)
	if err != nil {
		return eventnewdate.Catalog{}, err
	}
	if err := catalog.Validate(); err != nil {
		return eventnewdate.Catalog{}, err
	}
	return catalog, nil
}

func (c *Child) activity(catalog eventnewdate.Catalog) (eventnewdate.Activity, error) {
	activity, found := catalog.ActivityOf(c.ActivityID)
	if !found {
		return eventnewdate.Activity{}, appevents.ErrCatalogueMissing
	}
	return activity, nil
}

// CheckCatalogueTx is the module's pinned-catalogue readiness gate.
func (c *Child) CheckCatalogueTx(ctx context.Context, q tx.Queryer, activityID int64, revision string) error {
	if c == nil || c.Content == nil || activityID != c.ActivityID || c.ActivityID <= 0 {
		return appevents.ErrCatalogueMissing
	}
	catalog, err := c.Content.EventNewDateCatalogTx(ctx, q, revision)
	if err != nil {
		if errors.Is(err, eventnewdate.ErrUnavailable) {
			return appevents.ErrCatalogueMissing
		}
		return err
	}
	if err := catalog.Validate(); err != nil {
		return appevents.ErrCatalogueMissing
	}
	if _, err := c.activity(catalog); err != nil {
		return appevents.ErrCatalogueMissing
	}
	return nil
}

// DetailsTx builds the MID 229 projection without writing a state row.
func (c *Child) DetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	return c.ExactDetailsTx(ctx, q, playerID, occurrence, appevents.DefinitionRecord{}, at)
}

// ExactDetailsTx pins the details projection to the occurrence's exact
// definition revision and content pin.
func (c *Child) ExactDetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, definition appevents.DefinitionRecord, at time.Time) (map[string]any, error) {
	if !c.detailsReady() || q == nil || !playerID.Valid() || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != c.ActivityID {
		return nil, d.ErrInvalid
	}
	if definition.ContentRevision != "" {
		if err := c.CheckCatalogueTx(ctx, q, occurrence.ActivityID, definition.ContentRevision); err != nil {
			return nil, err
		}
	}
	state, found, err := c.Store.ReadNewDateStateTx(ctx, q, playerID, occurrence.ID)
	if err != nil {
		return nil, err
	}
	if !found {
		state = d.State{}
	}
	return d.Details(state, modes.Day(at))
}

// ClaimRewardTx grants the next counted dating gift inside the MutationRunner
// transaction, adding the selected hero (1107 day 7, 1126 day 3) or its stone
// scroll (1126 days 4-7) before the shared ChoiceGrant settles the lines.
func (c *Child) ClaimRewardTx(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest) (appevents.ClaimResult, error) {
	if !c.claimReady() || request.ActivityID != c.ActivityID || !request.HasAward {
		return appevents.ClaimResult{}, appevents.ErrClaimRejected
	}
	if request.Choice != 0 || len(request.ChoiceIDs) > 0 {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	if scope.Occurrence.ID <= 0 || scope.Occurrence.ActivityID != c.ActivityID ||
		scope.Occurrence.State(scope.TimedOperation.DecisionAt()) != events.PhaseRunning ||
		scope.Definition.Body.Archetype != events.ArchetypeMinigame {
		return appevents.ClaimResult{}, appevents.ErrClaimRejected
	}
	catalog, err := c.loadCatalog(ctx, scope.Tx, scope.ContentRevision)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	activity, err := c.activity(catalog)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	at := scope.TimedOperation.DecisionAt()
	gameDay := modes.Day(at)
	state, err := c.Store.LockNewDateStateTx(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID, d.State{}, at)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	row, next, err := d.Claim(state, activity, request.AwardID, gameDay)
	if err != nil {
		return appevents.ClaimResult{}, claimError(err)
	}
	result, err := c.Entitlements.ClaimTx(ctx, scope, appevents.Entitlement{RowID: request.AwardID, Period: appevents.PermanentPeriod(), Choice: 1},
		func(ctx context.Context, read appevents.RewardReadScope) ([]events.RewardLine, error) {
			return c.claimLines(ctx, read, activity, row, state.HeroID)
		})
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	if err := c.Store.SaveNewDateStateTx(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID, next, at); err != nil {
		return appevents.ClaimResult{}, err
	}
	return appevents.ClaimResult{Awards: result.Awards, BaseInfo: baseInfo(next, gameDay)}, nil
}

// claimLines appends the day's selected-hero bonus to the table gift lines.
func (c *Child) claimLines(ctx context.Context, read appevents.RewardReadScope, activity eventnewdate.Activity, row eventnewdate.Row, heroID int64) ([]events.RewardLine, error) {
	lines := make([]events.RewardLine, 0, len(row.Lines)+1)
	for _, line := range row.Lines {
		lines = append(lines, events.RewardLine{Kind: line.Kind, ItemID: line.ItemID, ResourceKey: line.ResourceKey, Amount: line.Amount})
	}
	if activity.ActivityID == eventnewdate.FirstActivityID && row.Day == eventnewdate.DayCount {
		return append(lines, events.RewardLine{Kind: events.RewardKindHero, ItemID: heroID, Amount: 1}), nil
	}
	if activity.ActivityID != eventnewdate.SecondActivityID {
		return lines, nil
	}
	if row.ScrollNum < 0 {
		return append(lines, events.RewardLine{Kind: events.RewardKindHero, ItemID: heroID, Amount: 1}), nil
	}
	if row.ScrollNum == 0 {
		return lines, nil
	}
	stoneID, err := c.stoneItemID(ctx, read, heroID)
	if err != nil {
		return nil, err
	}
	return append(lines, events.RewardLine{Kind: events.RewardKindItem, ItemID: stoneID, Amount: row.ScrollNum}), nil
}

// stoneItemID resolves the selected hero's stone item from the pinned content.
func (c *Child) stoneItemID(ctx context.Context, read appevents.RewardReadScope, heroID int64) (int64, error) {
	if c.Entitlements.Grant.HeroContent == nil || c.Entitlements.Grant.Fragments == nil {
		return 0, appevents.ErrUnavailable
	}
	policy, err := c.Entitlements.Grant.HeroContent.HeroNormalSummonTx(ctx, read.Query, read.ContentRevision, heroID)
	if err != nil {
		return 0, err
	}
	fragments, err := c.Entitlements.Grant.Fragments.HeroFragmentsTx(ctx, read.Query, read.ContentRevision, policy.Template.OriginTableID)
	if err != nil {
		return 0, err
	}
	if fragments[0] <= 0 {
		return 0, appevents.ErrUnavailable
	}
	return fragments[0], nil
}

// SelectHero sets the initial presenting partner through the shared mutation
// runtime and returns the refreshed base_info object the window assigns.
func (c *Child) SelectHero(ctx context.Context, actor identity.ActorContext, request SelectHeroRequest, op operation.Context) (map[string]any, error) {
	if !c.selectReady() || request.ActivityID != c.ActivityID || request.HeroID <= 0 {
		return nil, appevents.ErrUnavailable
	}
	parameters, err := json.Marshal(map[string]any{"hero_id": request.HeroID})
	if err != nil {
		return nil, err
	}
	mutation := appevents.MutationRequest{ActivityID: c.ActivityID, Action: SelectAction, Parameters: parameters,
		ResultSchema: baseSchema, PolicyVersion: d.PolicyID}
	raw, err := c.Mutations.Run(ctx, actor, op, mutation, func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
		catalog, err := c.loadCatalog(ctx, scope.Tx, scope.ContentRevision)
		if err != nil {
			return nil, err
		}
		activity, err := c.activity(catalog)
		if err != nil {
			return nil, err
		}
		at := scope.TimedOperation.DecisionAt()
		if scope.Occurrence.ID <= 0 || scope.Occurrence.ActivityID != c.ActivityID ||
			scope.Occurrence.State(at) != events.PhaseRunning || scope.Definition.Body.Archetype != events.ArchetypeMinigame {
			return nil, appevents.ErrClaimRejected
		}
		state, err := c.Store.LockNewDateStateTx(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID, d.State{}, at)
		if err != nil {
			return nil, err
		}
		next, err := d.Select(state, activity, request.HeroID)
		if err != nil {
			return nil, claimError(err)
		}
		if err := c.Store.SaveNewDateStateTx(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID, next, at); err != nil {
			return nil, err
		}
		return json.Marshal(baseInfo(next, modes.Day(at)))
	})
	if err != nil {
		return nil, err
	}
	return decodeBaseInfo(raw)
}

// ChangeHero clears the partner through the shared mutation runtime after
// debiting the catalogue's rechoose price and preserving the dating progress.
func (c *Child) ChangeHero(ctx context.Context, actor identity.ActorContext, activityID int64, op operation.Context) (map[string]any, error) {
	if !c.selectReady() || activityID != c.ActivityID {
		return nil, appevents.ErrUnavailable
	}
	parameters := json.RawMessage("{}")
	mutation := appevents.MutationRequest{ActivityID: c.ActivityID, Action: ChangeAction, Parameters: parameters,
		ResultSchema: baseSchema, PolicyVersion: d.PolicyID}
	raw, err := c.Mutations.Run(ctx, actor, op, mutation, func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
		catalog, err := c.loadCatalog(ctx, scope.Tx, scope.ContentRevision)
		if err != nil {
			return nil, err
		}
		activity, err := c.activity(catalog)
		if err != nil {
			return nil, err
		}
		at := scope.TimedOperation.DecisionAt()
		if scope.Occurrence.ID <= 0 || scope.Occurrence.ActivityID != c.ActivityID ||
			scope.Occurrence.State(at) != events.PhaseRunning || scope.Definition.Body.Archetype != events.ArchetypeMinigame {
			return nil, appevents.ErrClaimRejected
		}
		state, err := c.Store.LockNewDateStateTx(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID, d.State{}, at)
		if err != nil {
			return nil, err
		}
		next, err := d.Change(state)
		if err != nil {
			return nil, claimError(err)
		}
		if activity.RechooseCost > 0 {
			if c.Costs == nil {
				return nil, appevents.ErrUnavailable
			}
			cost := appi5.MaterialCost{Scalars: []appi5.ScalarMaterialCost{{ResourceKey: "crystal", Amount: activity.RechooseCost}}}
			if _, err := c.Costs.DebitMaterialCostTx(ctx, scope.Tx, scope.Actor.PlayerID, cost, scope.GrantOperation); err != nil {
				return nil, err
			}
		}
		if err := c.Store.SaveNewDateStateTx(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID, next, at); err != nil {
			return nil, err
		}
		return json.Marshal(baseInfo(next, modes.Day(at)))
	})
	if err != nil {
		return nil, err
	}
	return decodeBaseInfo(raw)
}

// decodeBaseInfo turns the runner's stored base_info JSON back into the map
// the window assigns.
func decodeBaseInfo(raw json.RawMessage) (map[string]any, error) {
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		return nil, err
	}
	return body, nil
}

func baseInfo(state d.State, gameDay int64) map[string]any {
	isLogin := int64(0)
	if d.IsLogin(state, gameDay) {
		isLogin = 1
	}
	return map[string]any{"hero_id": state.HeroID, "dating_day": state.DatingDay, "is_login": isLogin}
}

func claimError(err error) error {
	switch {
	case errors.Is(err, d.ErrInvalid):
		return appevents.ErrClaimMalformed
	case errors.Is(err, d.ErrRefused), errors.Is(err, d.ErrUnavailable):
		return appevents.ErrClaimRejected
	default:
		return err
	}
}

// SettleMinigameTx settles nothing: an unclaimed dating gift simply expires
// with the occurrence.
func (c *Child) SettleMinigameTx(ctx context.Context, t tx.Tx, occurrence events.Occurrence, at time.Time) error {
	if !c.detailsReady() || t == nil || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != c.ActivityID {
		return d.ErrInvalid
	}
	return nil
}

// PurgeMinigameTx deletes one bounded batch of state rows 15 days after their
// occurrence settled.
func (c *Child) PurgeMinigameTx(ctx context.Context, t tx.Tx, settledBefore time.Time, limit int) (int64, error) {
	if !c.detailsReady() || t == nil || settledBefore.IsZero() || limit <= 0 {
		return 0, d.ErrInvalid
	}
	return c.Store.PurgeNewDateSettledTx(ctx, t, settledBefore, limit)
}

var (
	_ appevents.ActivityDetailBuilder      = (*Child)(nil)
	_ appevents.ExactActivityDetailBuilder = (*Child)(nil)
	_ appevents.TransactionalClaims        = (*Child)(nil)
	_ appevents.MinigameChild              = (*Child)(nil)
	_ appevents.CatalogueReadiness         = (*Child)(nil)
)
