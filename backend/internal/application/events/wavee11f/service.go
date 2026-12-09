// Package wavee11f applies the two Wave E11F activities on the shared event
// foundation: 1222 Gift Pack Push (MIDs 2993/2994/2995/2996) and 1184 Tutoring
// (MIDs 2755/2757/2758). Every mutation runs through the shared MutationRunner,
// so the operation receipt, the exact definition revision and the pinned
// catalogue answer a replay before any rule runs. All progress lives in the
// shared claim ledger; 1222 pushes and clicks are idempotent ledger rows and
// 1184 attempts and daily resets are counted from the ledger.
package wavee11f

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee11f"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/modes"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const (
	pushAction       = "gift-push"
	pushSchema       = "gxb.events.wavee11f.gift_push.v1"
	clickAction      = "gift-push-click"
	clickSchema      = "gxb.events.wavee11f.gift_push_click.v1"
	conditionAction  = "gift-push-condition"
	conditionSchema  = "gxb.events.wavee11f.gift_push_condition.v1"
	tutorEndAction   = "tutor-end"
	tutorEndSchema   = "gxb.events.wavee11f.tutor_end.v1"
	tutorResetAction = "tutor-reset"
	tutorResetSchema = "gxb.events.wavee11f.tutor_reset.v1"

	tutorCoinKey = "tutor_coin"
)

// TutorEndRequest is the stock TUTOR_END_CAMPAIGN body (BattleCreate.lua:
// 4126-4133 plus the model-injected mode, Tutor.lua:46). Only campaign_id,
// star and mode decide the result; the battle report fields are carried for
// the receipt fingerprint.
type TutorEndRequest struct {
	CampaignID int64   `json:"campaign_id"`
	Star       int64   `json:"star"`
	AliveNum   int64   `json:"alive_num,omitempty"`
	HeroIDs    []int64 `json:"hero_ids,omitempty"`
	HeroStars  []int64 `json:"hero_stars,omitempty"`
	Mode       int64   `json:"mode"`
}

// Claims reads the shared claim ledger of one occurrence and period.
type Claims interface {
	ClaimChoiceCountsTx(context.Context, tx.Queryer, int64, int64, string) (int64, map[int]int64, error)
	RecentClaimsTx(context.Context, tx.Queryer, int64, int64, string, int) ([]appevents.Claim, error)
}

// Occurrences reads the running occurrence of one compiled activity.
type Occurrences interface {
	ActiveOccurrenceTx(context.Context, tx.Queryer, int64, int64, time.Time) (*events.Occurrence, error)
}

// Charges reads the canonical paid rows of the pushed giftpush2.lua products
// in one window, so a purchased offer is not projected again after reconnect.
type Charges interface {
	PlayerProductCountsTx(context.Context, tx.Queryer, identity.PlayerID, time.Time, time.Time, []int64) (map[int64]int64, error)
}

// Clock reads authoritative time for the read-only routes.
type Clock interface {
	Now(context.Context) (time.Time, error)
}

// Scalars credits the tutor_coin reward inside the clear transaction. It is the
// I5 owner's lock order: economy owner, then the scalar row.
type Scalars interface {
	LockEconomyOwnerTx(context.Context, tx.Tx, identity.PlayerID) error
	LockScalarTx(context.Context, tx.Tx, identity.PlayerID, string, time.Time) (economy.ScalarBalance, bool, error)
	SaveScalarTx(context.Context, tx.Tx, economy.ScalarBalance, bool) error
}

// Child is one Wave E11F activity. Mutations is a pointer so composition can
// attach the shared runner after the module list exists.
type Child struct {
	ActivityID   int64
	Claims       Claims
	Costs        appi5.TxMaterialCostDebiter
	Charges      Charges
	Scalars      Scalars
	Occurrences  Occurrences
	Clock        Clock
	Reads        tx.Runner
	Entitlements appevents.Entitlements
	Mutations    *appevents.MutationRunner
}

func (c *Child) detailsReady() bool {
	if c == nil || c.Claims == nil {
		return false
	}
	switch c.ActivityID {
	case d.ActivityGiftPushID:
		return c.Charges != nil
	case d.ActivityTutorID:
		return true
	default:
		return false
	}
}

func (c *Child) mutationReady() bool {
	if c == nil || !c.detailsReady() || c.Entitlements.Claims == nil || c.Mutations == nil {
		return false
	}
	switch c.ActivityID {
	case d.ActivityGiftPushID:
		return true
	case d.ActivityTutorID:
		return c.Costs != nil && c.Scalars != nil
	default:
		return false
	}
}

func (c *Child) readReady() bool {
	return c != nil && c.detailsReady() && c.Occurrences != nil && c.Clock != nil && c.Reads.DB != nil
}

// DetailsTx builds the MID 234 details object from indexed reads only.
func (c *Child) DetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	if !c.detailsReady() || q == nil || !playerID.Valid() || occurrence.ID <= 0 || at.IsZero() ||
		occurrence.ActivityID != c.ActivityID {
		return nil, appevents.ErrUnavailable
	}
	switch c.ActivityID {
	case d.ActivityGiftPushID:
		pushed, err := c.conditionCount(ctx, q, playerID, occurrence.ID)
		if err != nil {
			return nil, err
		}
		pushes, err := c.recentClaims(ctx, q, playerID, occurrence.ID, d.GiftPushPushPeriod, d.GiftPushPushReadLimit)
		if err != nil {
			return nil, err
		}
		redeemed, err := c.redeemedOffers(ctx, q, playerID, pushes, occurrence, at)
		if err != nil {
			return nil, err
		}
		records := make([]d.PushRecord, 0, len(pushes))
		for _, claim := range pushes {
			if redeemed[claim.Tier] {
				continue
			}
			records = append(records, d.PushRecord{ChargeID: claim.Tier, PushTime: claim.ClaimedAt.Unix()})
		}
		return d.GiftPushDetails(pushed, records), nil
	case d.ActivityTutorID:
		states, err := c.tutorStates(ctx, q, playerID, occurrence.ID, at)
		if err != nil {
			return nil, err
		}
		return d.TutorDetails(states), nil
	default:
		return nil, appevents.ErrUnavailable
	}
}

// redeemedOffers reports the pushed offers whose product was bought after the
// push: the client drops such an offer on the recharge event
// (GiftPush.lua:311-319), so a reconnect must not project it again.
func (c *Child) redeemedOffers(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, pushes []appevents.Claim, occurrence events.Occurrence, at time.Time) (map[int64]bool, error) {
	out := make(map[int64]bool, len(pushes))
	to := at.UTC()
	if occurrence.EndsAt != nil && occurrence.EndsAt.Before(to) {
		to = occurrence.EndsAt.UTC()
	}
	for _, push := range pushes {
		from := push.ClaimedAt.UTC()
		if !to.After(from) {
			continue
		}
		counts, err := c.Charges.PlayerProductCountsTx(ctx, q, playerID, from, to, []int64{push.Tier})
		if err != nil {
			return nil, err
		}
		if counts[push.Tier] > 0 {
			out[push.Tier] = true
		}
	}
	return out, nil
}

// ExactDetailsTx pins the details projection to the occurrence's exact
// definition revision and content.
func (c *Child) ExactDetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, definition appevents.DefinitionRecord, at time.Time) (map[string]any, error) {
	if definition.ContentRevision == "" {
		return nil, appevents.ErrCatalogueMissing
	}
	if err := c.CheckCatalogueTx(ctx, q, occurrence.ActivityID, definition.ContentRevision); err != nil {
		return nil, err
	}
	return c.DetailsTx(ctx, q, playerID, occurrence, at)
}

// CheckCatalogueTx is the pinned-catalogue gate. Both activities grant only
// from compiled tables, so a non-empty exact revision is the whole gate: 1222
// pushes charge offers with no grant, and 1184 credits its fixed tutor_coin
// through the I5 scalar owner.
func (c *Child) CheckCatalogueTx(ctx context.Context, q tx.Queryer, activityID int64, revision string) error {
	if c == nil || q == nil || activityID != c.ActivityID || revision == "" {
		return appevents.ErrCatalogueMissing
	}
	if activityID != d.ActivityGiftPushID && activityID != d.ActivityTutorID {
		return appevents.ErrCatalogueMissing
	}
	return nil
}

// Push serves MID 2993 GIFT_PUSH_NEW: record the pushed offer once. UNKNOWN:
// whether a real recharge push notice must be delivered; none is sent here.
func (c *Child) Push(ctx context.Context, actor identity.ActorContext, chargeID int64, op operation.Context) (map[string]any, error) {
	if err := c.pushReady(); err != nil {
		return nil, err
	}
	if !d.PushOfferKnown(chargeID) {
		return nil, appevents.ErrClaimMalformed
	}
	parameters, err := json.Marshal(map[string]int64{"gift_id": chargeID})
	if err != nil {
		return nil, err
	}
	return c.run(ctx, actor, op, appevents.MutationRequest{
		ActivityID: c.ActivityID, Action: pushAction, Parameters: parameters,
		ResultSchema: pushSchema, PolicyVersion: d.PolicyID,
	}, func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
		return c.ledgerBody(ctx, scope, chargeID, d.GiftPushPushPeriod, "push")
	})
}

// PushClick serves MID 2996 GIFT_PUSH_NEW_CLICK: record the displayed offer
// once. The push row stays in the details, because the client removes the
// offer on the recharge event, not on this impression.
func (c *Child) PushClick(ctx context.Context, actor identity.ActorContext, chargeID int64, op operation.Context) (map[string]any, error) {
	if err := c.pushReady(); err != nil {
		return nil, err
	}
	if !d.PushOfferKnown(chargeID) {
		return nil, appevents.ErrClaimMalformed
	}
	parameters, err := json.Marshal(map[string]int64{"gift_id": chargeID})
	if err != nil {
		return nil, err
	}
	return c.run(ctx, actor, op, appevents.MutationRequest{
		ActivityID: c.ActivityID, Action: clickAction, Parameters: parameters,
		ResultSchema: clickSchema, PolicyVersion: d.PolicyID,
	}, func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
		return c.ledgerBody(ctx, scope, chargeID, d.GiftPushClickPeriod, "click")
	})
}

func (c *Child) pushReady() error {
	if c == nil || c.ActivityID != d.ActivityGiftPushID || !c.mutationReady() {
		return appevents.ErrUnavailable
	}
	return nil
}

func (c *Child) ledgerBody(ctx context.Context, scope appevents.MutationScope, chargeID int64, period, label string) (json.RawMessage, error) {
	if !scope.Occurrence.Active(scope.TimedOperation.DecisionAt()) {
		return nil, refused("the activity is not running")
	}
	claim := appevents.Claim{
		PlayerID: int64(scope.Actor.PlayerID), OccurrenceID: scope.Occurrence.ID, Tier: chargeID,
		Period: period, Choice: 1, ClaimedAt: scope.TimedOperation.DecisionAt().UTC(),
		GrantReceipt: claimBusinessKey(scope, label, chargeID),
	}
	if _, _, err := c.Entitlements.Claims.InsertClaimTx(ctx, scope.Tx, claim); err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{})
}

// ConditionCount serves MID 2994 GIFT_PUSH_CONDITION_COUNT: append count
// increments of the backend-counted condition 16. UNKNOWN: which battle events
// the client counts as condition 16; only the reported count is stored.
func (c *Child) ConditionCount(ctx context.Context, actor identity.ActorContext, condition, count int64, op operation.Context) (map[string]any, error) {
	if c == nil || c.ActivityID != d.ActivityGiftPushID || !c.mutationReady() {
		return nil, appevents.ErrUnavailable
	}
	if err := d.GiftPushConditionAllowed(condition, count); err != nil {
		return nil, ruleError(err)
	}
	parameters, err := json.Marshal(map[string]int64{"condition": condition, "count": count})
	if err != nil {
		return nil, err
	}
	return c.run(ctx, actor, op, appevents.MutationRequest{
		ActivityID: c.ActivityID, Action: conditionAction, Parameters: parameters,
		ResultSchema: conditionSchema, PolicyVersion: d.PolicyID,
	}, func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
		if !scope.Occurrence.Active(scope.TimedOperation.DecisionAt()) {
			return nil, refused("the activity is not running")
		}
		used, _, err := c.Claims.ClaimChoiceCountsTx(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID, d.GiftPushConditionPeriod)
		if err != nil {
			return nil, err
		}
		if used+count > d.GiftPushMaxConditionTotal {
			return nil, refused("condition count cap reached")
		}
		for offset := int64(0); offset < count; offset++ {
			claim := appevents.Claim{
				PlayerID: int64(scope.Actor.PlayerID), OccurrenceID: scope.Occurrence.ID, Tier: used + offset + 1,
				Period: d.GiftPushConditionPeriod, Choice: 1, ClaimedAt: scope.TimedOperation.DecisionAt().UTC(),
				GrantReceipt: claimBusinessKey(scope, "condition", used+offset+1),
			}
			_, inserted, err := c.Entitlements.Claims.InsertClaimTx(ctx, scope.Tx, claim)
			if err != nil {
				return nil, err
			}
			if !inserted {
				return nil, refused("the condition increment is already recorded")
			}
		}
		return json.Marshal(map[string]any{"condition": condition, "count": used + count})
	})
}

// GiftPushInfo serves MID 2995 GIFT_PUSH_INFO: the server-counted condition 16
// (GiftPush.lua:84-95).
func (c *Child) GiftPushInfo(ctx context.Context, actor identity.ActorContext, op operation.Context) (map[string]any, error) {
	if c == nil || c.ActivityID != d.ActivityGiftPushID || !c.readReady() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	at, err := c.Clock.Now(ctx)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	_, err = c.Reads.Run(ctx, op, appi5.DefaultProfile(), tx.Options{Isolation: tx.RepeatableRead, ReadOnly: true},
		tx.RetryPolicy{MaxAttempts: 1}, nil, func(ctx context.Context, scope tx.Scope) error {
			occurrence, err := c.Occurrences.ActiveOccurrenceTx(ctx, scope.Tx, int64(actor.LogicalServerID), d.ActivityGiftPushID, at)
			if err != nil {
				return err
			}
			if occurrence == nil {
				return refused("the activity is not running")
			}
			total, err := c.conditionCount(ctx, scope.Tx, actor.PlayerID, occurrence.ID)
			if err != nil {
				return err
			}
			out = d.GiftPushConditionInfo(total)
			return nil
		})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// TutorInfo serves MID 2755 TUTOR_INFO: every compiled campaign with its stored
// progress (Tutor.lua:29-41).
func (c *Child) TutorInfo(ctx context.Context, actor identity.ActorContext, op operation.Context) (map[string]any, error) {
	if c == nil || c.ActivityID != d.ActivityTutorID || !c.readReady() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	at, err := c.Clock.Now(ctx)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	_, err = c.Reads.Run(ctx, op, appi5.DefaultProfile(), tx.Options{Isolation: tx.RepeatableRead, ReadOnly: true},
		tx.RetryPolicy{MaxAttempts: 1}, nil, func(ctx context.Context, scope tx.Scope) error {
			occurrence, err := c.Occurrences.ActiveOccurrenceTx(ctx, scope.Tx, int64(actor.LogicalServerID), d.ActivityTutorID, at)
			if err != nil {
				return err
			}
			if occurrence == nil {
				return refused("the activity is not running")
			}
			states, err := c.tutorStates(ctx, scope.Tx, actor.PlayerID, occurrence.ID, at)
			if err != nil {
				return err
			}
			out = d.TutorDetails(states)
			return nil
		})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// TutorEnd serves MID 2757 TUTOR_END_CAMPAIGN: record one attempt, credit the
// failed-clear tutor coin and report the campaign.
func (c *Child) TutorEnd(ctx context.Context, actor identity.ActorContext, request TutorEndRequest, op operation.Context) (map[string]any, error) {
	if c == nil || c.ActivityID != d.ActivityTutorID || !c.mutationReady() {
		return nil, appevents.ErrUnavailable
	}
	campaign, found := d.TutorCampaignOf(request.CampaignID)
	if !found {
		return nil, appevents.ErrClaimMalformed
	}
	if err := d.TutorEndAllowed(campaign, request.Mode, request.Star, 0); err != nil {
		return nil, ruleError(err)
	}
	parameters, err := json.Marshal(request)
	if err != nil {
		return nil, err
	}
	return c.run(ctx, actor, op, appevents.MutationRequest{
		ActivityID: c.ActivityID, Action: tutorEndAction, Parameters: parameters,
		ResultSchema: tutorEndSchema, PolicyVersion: d.PolicyID,
	}, func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
		return c.tutorEndBody(ctx, scope, request)
	})
}

func (c *Child) tutorEndBody(ctx context.Context, scope appevents.MutationScope, request TutorEndRequest) (json.RawMessage, error) {
	at := scope.TimedOperation.DecisionAt()
	if !scope.Occurrence.Active(at) {
		return nil, refused("the activity is not running")
	}
	campaign, found := d.TutorCampaignOf(request.CampaignID)
	if !found {
		return nil, appevents.ErrClaimMalformed
	}
	period := d.TutorChallengePeriod(campaign.ID)
	used, choices, err := c.Claims.ClaimChoiceCountsTx(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID, period)
	if err != nil {
		return nil, err
	}
	if err := d.TutorEndAllowed(campaign, request.Mode, request.Star, used); err != nil {
		return nil, ruleError(err)
	}
	claim := appevents.Claim{
		PlayerID: int64(scope.Actor.PlayerID), OccurrenceID: scope.Occurrence.ID, Tier: used + 1,
		Period: period, Choice: int(request.Star) + 1, ClaimedAt: at.UTC(),
		GrantReceipt: claimBusinessKey(scope, "tutor-end", used+1),
	}
	stored, inserted, err := c.Entitlements.Claims.InsertClaimTx(ctx, scope.Tx, claim)
	if err != nil {
		return nil, err
	}
	if !inserted {
		return nil, refused("the clear is already recorded")
	}
	coin, err := d.TutorCoinAward(campaign, request.Mode)
	if err != nil {
		return nil, ruleError(err)
	}
	if err := c.creditTutorCoin(ctx, scope.Tx, scope.Actor.PlayerID, coin, at); err != nil {
		return nil, err
	}
	resets, err := c.resetTimes(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID, campaign.ID, at)
	if err != nil {
		return nil, err
	}
	reply := tutorReply(campaign, used+1, d.TutorBestStar(bestStar(choices), request.Star), resets, coin)
	if err := c.finishClaim(ctx, scope, stored, reply); err != nil {
		return nil, err
	}
	return json.Marshal(reply)
}

// creditTutorCoin adds the clear's tutor coin to the canonical scalar. The
// economy owner lock must precede the scalar row lock; a missing row is a
// canonical zero and is created by the same save.
func (c *Child) creditTutorCoin(ctx context.Context, t tx.Tx, playerID identity.PlayerID, coin int64, at time.Time) error {
	if coin <= 0 {
		return nil
	}
	if err := c.Scalars.LockEconomyOwnerTx(ctx, t, playerID); err != nil {
		return err
	}
	balance, exists, err := c.Scalars.LockScalarTx(ctx, t, playerID, tutorCoinKey, at.UTC())
	if err != nil {
		return err
	}
	if exists {
		balance, err = balance.Credit(coin, at.UTC())
		if err != nil {
			return err
		}
	} else {
		balance = economy.ScalarBalance{PlayerID: playerID, ResourceKey: tutorCoinKey, Amount: coin, StateVersion: 1, UpdatedAt: at.UTC()}
	}
	return c.Scalars.SaveScalarTx(ctx, t, balance, exists)
}

// TutorReset serves MID 2758 TUTOR_RESET_HERO: debit the daily reset price and
// record the reset. The rented-hero selection itself comes from the guild
// rental route (MID 2768), which this slice does not serve, so rent_heroes
// stays empty. UNKNOWN: which heroes a reset should rent and for how long.
func (c *Child) TutorReset(ctx context.Context, actor identity.ActorContext, campaignID, mode int64, op operation.Context) (map[string]any, error) {
	if c == nil || c.ActivityID != d.ActivityTutorID || !c.mutationReady() {
		return nil, appevents.ErrUnavailable
	}
	if _, found := d.TutorCampaignOf(campaignID); !found {
		return nil, appevents.ErrClaimMalformed
	}
	parameters, err := json.Marshal(map[string]int64{"campaign_id": campaignID, "mode": mode})
	if err != nil {
		return nil, err
	}
	return c.run(ctx, actor, op, appevents.MutationRequest{
		ActivityID: c.ActivityID, Action: tutorResetAction, Parameters: parameters,
		ResultSchema: tutorResetSchema, PolicyVersion: d.PolicyID,
	}, func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
		return c.tutorResetBody(ctx, scope, campaignID)
	})
}

func (c *Child) tutorResetBody(ctx context.Context, scope appevents.MutationScope, campaignID int64) (json.RawMessage, error) {
	at := scope.TimedOperation.DecisionAt()
	if !scope.Occurrence.Active(at) {
		return nil, refused("the activity is not running")
	}
	if _, found := d.TutorCampaignOf(campaignID); !found {
		return nil, appevents.ErrClaimMalformed
	}
	// Fail closed before charging crystals: rented-hero selection (MID 2768) is
	// not implemented yet, so charging 100 crystals would reset nothing.
	return nil, refused("no rented hero to reset")
}

func (c *Child) conditionCount(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrenceID int64) (int64, error) {
	total, _, err := c.Claims.ClaimChoiceCountsTx(ctx, q, int64(playerID), occurrenceID, d.GiftPushConditionPeriod)
	return total, err
}

func (c *Child) resetTimes(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrenceID, campaignID int64, at time.Time) (int64, error) {
	total, _, err := c.Claims.ClaimChoiceCountsTx(ctx, q, int64(playerID), occurrenceID, d.TutorResetPeriod(campaignID, modes.Day(at)))
	return total, err
}

func (c *Child) recentClaims(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrenceID int64, period string, limit int) ([]appevents.Claim, error) {
	return c.Claims.RecentClaimsTx(ctx, q, int64(playerID), occurrenceID, period, limit)
}

func (c *Child) tutorStates(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrenceID int64, at time.Time) ([]d.TutorCampaignState, error) {
	day := modes.Day(at)
	states := make([]d.TutorCampaignState, 0, len(d.TutorCampaigns))
	for _, campaign := range d.TutorCampaigns {
		used, choices, err := c.Claims.ClaimChoiceCountsTx(ctx, q, int64(playerID), occurrenceID, d.TutorChallengePeriod(campaign.ID))
		if err != nil {
			return nil, err
		}
		resets, _, err := c.Claims.ClaimChoiceCountsTx(ctx, q, int64(playerID), occurrenceID, d.TutorResetPeriod(campaign.ID, day))
		if err != nil {
			return nil, err
		}
		states = append(states, d.TutorCampaignState{
			Campaign: campaign, ChallengeTimes: used, Star: bestStar(choices),
			ResetHeroTimes: resets, RentHeroUses: map[string]int64{},
		})
	}
	return states, nil
}

func tutorReply(campaign d.TutorCampaign, attempts, star, resets, coin int64) map[string]any {
	info := d.TutorCampaignInfo(d.TutorCampaignState{
		Campaign: campaign, ChallengeTimes: attempts, Star: star, ResetHeroTimes: resets,
	})
	reply := map[string]any{"campaign_info": info, "items": []any{}, "awards": []any{}}
	if coin > 0 {
		reply["awards"] = []any{map[string]any{"tutor_coin": coin}}
	}
	return reply
}

func bestStar(byChoice map[int]int64) int64 {
	best := int64(0)
	for choice, count := range byChoice {
		if count > 0 && int64(choice)-1 > best {
			best = int64(choice) - 1
		}
	}
	return best
}

func (c *Child) finishClaim(ctx context.Context, scope appevents.MutationScope, claim appevents.Claim, reply map[string]any) error {
	body, err := json.Marshal(reply)
	if err != nil {
		return err
	}
	claim.PayloadVersion = 1
	return c.Entitlements.Claims.UpdateClaimReplyTx(ctx, scope.Tx, claim, body)
}

func (c *Child) run(ctx context.Context, actor identity.ActorContext, op operation.Context, request appevents.MutationRequest, body appevents.MutationBody) (map[string]any, error) {
	raw, err := c.Mutations.Run(ctx, actor, op, request, body)
	if err != nil {
		return nil, err
	}
	var reply map[string]any
	if err := json.Unmarshal(raw, &reply); err != nil {
		return nil, err
	}
	return reply, nil
}

func claimBusinessKey(scope appevents.MutationScope, label string, key int64) string {
	return fmt.Sprintf("event:%d:%d:%s:%d:%s", scope.Occurrence.ID, int64(scope.Actor.PlayerID), label, key,
		scope.TimedOperation.Operation().ID.String())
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

// SettleMinigameTx settles nothing: every mutation writes its own claim.
func (c *Child) SettleMinigameTx(ctx context.Context, t tx.Tx, occurrence events.Occurrence, at time.Time) error {
	if c == nil || !c.detailsReady() || t == nil || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != c.ActivityID {
		return appevents.ErrUnavailable
	}
	return nil
}

// PurgeMinigameTx deletes nothing: the activities keep no state table.
func (c *Child) PurgeMinigameTx(context.Context, tx.Tx, time.Time, int) (int64, error) {
	return 0, nil
}

// Module is one activity's EA-17 registration.
func Module(child *Child) appevents.Module {
	return appevents.Module{
		ActivityID: child.ActivityID,
		Archetype:  events.ArchetypeMinigame,
		Details:    child,
		Minigame:   child,
		Catalogue:  child,
	}
}

var (
	_ appevents.ActivityDetailBuilder      = (*Child)(nil)
	_ appevents.ExactActivityDetailBuilder = (*Child)(nil)
	_ appevents.MinigameChild              = (*Child)(nil)
	_ appevents.CatalogueReadiness         = (*Child)(nil)
)
