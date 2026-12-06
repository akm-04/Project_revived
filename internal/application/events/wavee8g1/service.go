// Package wavee8g1 applies three commerce-independent dated activities on the
// shared event foundation: 1085 New Year Blessing (MID 229/231, 1397 and 1398),
// 1147 Cao Zhi's Exam Paper (MIDs 2566 and 2567) and 1170 Voice Actor Quiz
// (MID 2657). Every mutation runs through the shared MutationRunner and the
// shared claim ledger; each activity keeps only its own state row.
package wavee8g1

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/application/playerdirectory"
	"gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee8g1"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/itemsenergy"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const (
	wishAction       = "newyear_wish"
	quizStartAction  = "text_paper_quiz_start"
	quizAnswerAction = "text_paper_quiz_answer"
	cvLinkAction     = "cv_link_answer"

	wishSchema       = "gxb.events.wavee8g1.wish.v1"
	quizStartSchema  = "gxb.events.wavee8g1.quiz_start.v1"
	quizAnswerSchema = "gxb.events.wavee8g1.quiz_answer.v1"
	cvLinkSchema     = "gxb.events.wavee8g1.cv_link.v1"
)

// Claims reads the shared claim ledger rows of one occurrence.
type Claims interface {
	ClaimsForPlayerTx(context.Context, tx.Queryer, int64, int64, int) ([]appevents.Claim, error)
}

// Gifts expands one gift row of the caller-pinned content revision.
type Gifts interface {
	GiftLinesTxAtRevision(context.Context, tx.Queryer, string, int64, itemsenergy.UniformSource) ([]events.RewardLine, bool, error)
}

// Profiles reads the canonical player directory profile of a wish author.
type Profiles interface {
	ProfileTx(context.Context, tx.Queryer, identity.PlayerID) (playerdirectory.Profile, bool, error)
	ProfilesTx(context.Context, tx.Queryer, []identity.PlayerID) (map[identity.PlayerID]playerdirectory.Profile, error)
}

// Wishes is the event 1085 wish state port.
type Wishes interface {
	WishTx(context.Context, tx.Queryer, int64, identity.PlayerID) (d.Wish, bool, error)
	InsertWishTx(context.Context, tx.Tx, int64, identity.PlayerID, string, time.Time) (bool, error)
	WishCountTx(context.Context, tx.Queryer, int64) (int64, error)
	WishAtTx(context.Context, tx.Queryer, int64, int64) (d.Wish, bool, error)
	WishesTx(context.Context, tx.Queryer, int64, int) ([]d.Wish, error)
	PurgeWishSettledTx(context.Context, tx.Tx, time.Time, int) (int64, error)
}

// QuizStates is the event 1147 paper state port.
type QuizStates interface {
	ReadQuizStateTx(context.Context, tx.Queryer, int64, identity.PlayerID) (d.QuizState, bool, error)
	LockQuizStateTx(context.Context, tx.Tx, int64, identity.PlayerID, d.QuizState, time.Time) (d.QuizState, error)
	SaveQuizStateTx(context.Context, tx.Tx, int64, identity.PlayerID, d.QuizState, time.Time) error
	PurgeQuizSettledTx(context.Context, tx.Tx, time.Time, int) (int64, error)
}

// CvLinkStates is the event 1170 daily answer state port.
type CvLinkStates interface {
	ReadCvLinkStateTx(context.Context, tx.Queryer, int64, identity.PlayerID, int64) (d.CvLinkState, bool, error)
	InsertCvLinkStateTx(context.Context, tx.Tx, int64, identity.PlayerID, d.CvLinkState, time.Time) (bool, error)
	PurgeCvLinkSettledTx(context.Context, tx.Tx, time.Time, int) (int64, error)
}

// Occurrences reads the running occurrence of one compiled activity.
type Occurrences interface {
	ActiveOccurrenceTx(context.Context, tx.Queryer, int64, int64, time.Time) (*events.Occurrence, error)
}

// Clock reads PostgreSQL authoritative time for the one read-only route.
type Clock interface {
	Now(context.Context) (time.Time, error)
}

// CvLinkAnswer is the parsed MID 2657 request (CvLinkWindow.lua:136-145).
type CvLinkAnswer struct {
	IDs   []int64  `json:"ids"`
	Names []string `json:"names"`
}

// Child is one Wave E8G1 activity. Mutations is a pointer so composition can
// attach the shared runner after the module list exists.
type Child struct {
	ActivityID   int64
	Claims       Claims
	Gifts        Gifts
	Profiles     Profiles
	Wishes       Wishes
	Quiz         QuizStates
	CvLink       CvLinkStates
	Events       Occurrences
	Clock        Clock
	Reads        tx.Runner
	Entitlements appevents.Entitlements
	Mutations    *appevents.MutationRunner
}

func (c *Child) detailsReady() bool {
	if c == nil {
		return false
	}
	switch c.ActivityID {
	case d.NewYearBlessingActivityID:
		return c.Claims != nil && c.Wishes != nil
	case d.TextPaperQuizActivityID:
		return c.Quiz != nil
	case d.CvLinkActivityID:
		return c.CvLink != nil
	default:
		return false
	}
}

func (c *Child) mutationReady() bool {
	return c != nil && c.detailsReady() && c.Mutations != nil &&
		c.Entitlements.Claims != nil && c.Entitlements.Grant.Grants != nil
}

func (c *Child) claimReady() bool {
	return c.mutationReady() && c.Gifts != nil && c.Profiles != nil
}

// DetailsTx builds the MID 229/234 details object from indexed reads only.
func (c *Child) DetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	if !c.detailsReady() || q == nil || !playerID.Valid() || occurrence.ID <= 0 || at.IsZero() ||
		occurrence.ActivityID != c.ActivityID {
		return nil, appevents.ErrUnavailable
	}
	day := d.Day(at)
	switch c.ActivityID {
	case d.NewYearBlessingActivityID:
		claims, err := c.Claims.ClaimsForPlayerTx(ctx, q, int64(playerID), occurrence.ID, appevents.MaxClaimsLimit)
		if err != nil {
			return nil, err
		}
		_, sent, err := c.Wishes.WishTx(ctx, q, occurrence.ID, playerID)
		if err != nil {
			return nil, err
		}
		return d.NewYearBlessingDetails(hasPermanentClaim(claims, 1), sent), nil
	case d.TextPaperQuizActivityID:
		state, found, err := c.Quiz.ReadQuizStateTx(ctx, q, occurrence.ID, playerID)
		if err != nil {
			return nil, err
		}
		if !found {
			state = d.NewQuizState(day)
		}
		return d.QuizDetails(state, day), nil
	case d.CvLinkActivityID:
		state, found, err := c.CvLink.ReadCvLinkStateTx(ctx, q, occurrence.ID, playerID, day)
		if err != nil {
			return nil, err
		}
		if !found {
			state = d.CvLinkState{}
		}
		return d.CvLinkDetails(occurrence.ID, int64(playerID), day, state), nil
	default:
		return nil, appevents.ErrUnavailable
	}
}

// ExactDetailsTx pins the details projection to the occurrence's exact
// definition revision.
func (c *Child) ExactDetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, definition appevents.DefinitionRecord, at time.Time) (map[string]any, error) {
	if definition.ContentRevision == "" {
		return nil, appevents.ErrCatalogueMissing
	}
	if err := c.CheckCatalogueTx(ctx, q, occurrence.ActivityID, definition.ContentRevision); err != nil {
		return nil, err
	}
	return c.DetailsTx(ctx, q, playerID, occurrence, at)
}

// CheckCatalogueTx is the pinned-catalogue gate: every gift the activity can
// grant must expand from the caller's exact content revision. Event 1147 grants
// only mana lines, so its gate is the non-empty revision alone.
func (c *Child) CheckCatalogueTx(_ context.Context, q tx.Queryer, activityID int64, revision string) error {
	if c == nil || q == nil || activityID != c.ActivityID || revision == "" {
		return appevents.ErrCatalogueMissing
	}
	var giftIDs []int64
	switch activityID {
	case d.NewYearBlessingActivityID:
		giftIDs = []int64{d.OnlineGiftID, d.OfflineGiftID}
	case d.TextPaperQuizActivityID:
		return nil
	case d.CvLinkActivityID:
		giftIDs = []int64{d.CvLinkGiftID}
	default:
		return appevents.ErrCatalogueMissing
	}
	if c.Gifts == nil {
		return appevents.ErrUnavailable
	}
	for _, giftID := range giftIDs {
		lines, found, err := c.Gifts.GiftLinesTxAtRevision(context.Background(), q, revision, giftID, combat.NewStream([32]byte{byte(giftID)}))
		if err != nil {
			return err
		}
		if !found || len(lines) == 0 {
			return appevents.ErrCatalogueMissing
		}
	}
	return nil
}

// ClaimRewardTx serves event 1085's award-less MID 231 claim
// (Activity1085.lua:95 sends no award id). It grants one stock gift and answers
// the selected wish with its author's directory profile (:99-110).
func (c *Child) ClaimRewardTx(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest) (appevents.ClaimResult, error) {
	if c == nil || c.ActivityID != d.NewYearBlessingActivityID || !c.claimReady() || scope.Tx == nil || scope.Occurrence.ID <= 0 {
		return appevents.ClaimResult{}, appevents.ErrUnavailable
	}
	if request.ActivityID != d.NewYearBlessingActivityID || request.HasAward || request.Choice != 0 || len(request.ChoiceIDs) > 0 {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	at := scope.TimedOperation.DecisionAt()
	if at.IsZero() || !scope.Occurrence.Active(at) {
		return appevents.ClaimResult{}, refused("the activity is not running")
	}
	if !d.PrayerOpen(scope.Occurrence.StartsAt, at) {
		return appevents.ClaimResult{}, refused("the blessing has not started")
	}
	result, err := c.Entitlements.ClaimTx(ctx, scope,
		appevents.Entitlement{RowID: 1, Period: appevents.PermanentPeriod(), Choice: 1},
		func(ctx context.Context, read appevents.RewardReadScope) ([]events.RewardLine, error) {
			if !d.PrayerOpen(read.Occurrence.StartsAt, read.DecisionAt) {
				return nil, refused("the blessing has not started")
			}
			return c.giftLines(ctx, read, d.PrayerGiftID(read.Occurrence.StartsAt, read.DecisionAt))
		})
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	message, sender, err := c.prayer(ctx, scope)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	return appevents.ClaimResult{Awards: result.Awards, PrayMsg: &message, PrayPlayer: &sender}, nil
}

// prayer picks the claimed player's own deterministic wish, or an empty
// blessing from the claimant when nobody has wished yet. The selection is a
// pure function of the occurrence and player, so a new operation replaying an
// old entitlement answers the same wish.
func (c *Child) prayer(ctx context.Context, scope appevents.MutationScope) (string, appevents.Prayer, error) {
	own, found, err := c.Profiles.ProfileTx(ctx, scope.Tx, scope.Actor.PlayerID)
	if err != nil {
		return "", appevents.Prayer{}, err
	}
	if !found {
		return "", appevents.Prayer{}, appevents.ErrUnavailable
	}
	message := ""
	sender := own
	count, err := c.Wishes.WishCountTx(ctx, scope.Tx, scope.Occurrence.ID)
	if err != nil {
		return "", appevents.Prayer{}, err
	}
	if count > 0 {
		offset := (scope.Occurrence.ID + int64(scope.Actor.PlayerID)) % count
		wish, found, err := c.Wishes.WishAtTx(ctx, scope.Tx, scope.Occurrence.ID, offset)
		if err != nil {
			return "", appevents.Prayer{}, err
		}
		if found {
			author, present, err := c.Profiles.ProfileTx(ctx, scope.Tx, identity.PlayerID(wish.PlayerID))
			if err != nil {
				return "", appevents.Prayer{}, err
			}
			if present {
				message = wish.Msg
				sender = author
			}
		}
	}
	return message, appevents.Prayer{
		PlayerID: int64(sender.PlayerID), PlayerName: sender.Name, Level: sender.Level,
		Region: int64(scope.Occurrence.LogicalServerID), AvatarID: sender.AvatarID, AvatarFrameID: sender.AvatarFrameID,
	}, nil
}

// SubmitWish serves MID 1397 ADD_NEWYEAR_WISH. One wish per player per
// occurrence; the bound is the client's own 50-rune input limit.
func (c *Child) SubmitWish(ctx context.Context, actor identity.ActorContext, message string, op operation.Context) (map[string]any, error) {
	if c == nil || c.ActivityID != d.NewYearBlessingActivityID || !c.mutationReady() || c.Wishes == nil {
		return nil, appevents.ErrUnavailable
	}
	normalized, err := d.NormalizeWish(message)
	if err != nil {
		return nil, ruleError(err)
	}
	parameters, err := json.Marshal(map[string]string{"msg": normalized})
	if err != nil {
		return nil, err
	}
	return c.run(ctx, actor, op, wishAction, wishSchema, parameters,
		func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
			at := scope.TimedOperation.DecisionAt()
			if at.IsZero() || scope.Occurrence.State(at) != events.PhaseRunning {
				return nil, refused("the activity is not running")
			}
			inserted, err := c.Wishes.InsertWishTx(ctx, scope.Tx, scope.Occurrence.ID, scope.Actor.PlayerID, normalized, at)
			if err != nil {
				return nil, err
			}
			if !inserted {
				return nil, refused("the wish was already sent")
			}
			return json.RawMessage(`{}`), nil
		})
}

// BulletScreen serves MID 1398 GET_BULLET_SCREEN: the newest wishes of the
// running occurrence, up to activity_pray_bullet_screen_num (60).
func (c *Child) BulletScreen(ctx context.Context, actor identity.ActorContext, op operation.Context) (map[string]any, error) {
	if c == nil || c.ActivityID != d.NewYearBlessingActivityID || !c.detailsReady() || c.Profiles == nil ||
		c.Events == nil || c.Clock == nil {
		return nil, appevents.ErrUnavailable
	}
	at, err := c.Clock.Now(ctx)
	if err != nil {
		return nil, err
	}
	var messages []map[string]any
	_, err = c.Reads.Run(ctx, op, appi5.DefaultProfile(), tx.Options{Isolation: tx.RepeatableRead, ReadOnly: true}, tx.RetryPolicy{MaxAttempts: 1}, nil,
		func(ctx context.Context, scope tx.Scope) error {
			occurrence, err := c.Events.ActiveOccurrenceTx(ctx, scope.Tx, int64(actor.LogicalServerID), d.NewYearBlessingActivityID, at)
			if err != nil {
				return err
			}
			if occurrence == nil {
				return refused("the activity is not running")
			}
			wishes, err := c.Wishes.WishesTx(ctx, scope.Tx, occurrence.ID, int(d.BulletScreenLimit))
			if err != nil {
				return err
			}
			ids := make([]identity.PlayerID, 0, len(wishes))
			for _, wish := range wishes {
				ids = append(ids, identity.PlayerID(wish.PlayerID))
			}
			profiles, err := c.Profiles.ProfilesTx(ctx, scope.Tx, ids)
			if err != nil {
				return err
			}
			messages = make([]map[string]any, 0, len(wishes))
			for _, wish := range wishes {
				messages = append(messages, map[string]any{
					"name": profiles[identity.PlayerID(wish.PlayerID)].Name,
					"msg":  wish.Msg,
				})
			}
			return nil
		})
	if err != nil {
		return nil, err
	}
	return map[string]any{"messages": messages}, nil
}

// StartQuiz serves MID 2566 TEXT_PAPER_QUIZ_START.
func (c *Child) StartQuiz(ctx context.Context, actor identity.ActorContext, op operation.Context) (map[string]any, error) {
	if c == nil || c.ActivityID != d.TextPaperQuizActivityID || !c.mutationReady() || c.Quiz == nil {
		return nil, appevents.ErrUnavailable
	}
	return c.run(ctx, actor, op, quizStartAction, quizStartSchema, json.RawMessage(`{}`),
		func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
			at := scope.TimedOperation.DecisionAt()
			if at.IsZero() || scope.Occurrence.State(at) != events.PhaseRunning {
				return nil, refused("the activity is not running")
			}
			day := d.Day(at)
			state, err := c.Quiz.LockQuizStateTx(ctx, scope.Tx, scope.Occurrence.ID, scope.Actor.PlayerID, d.NewQuizState(day), at)
			if err != nil {
				return nil, err
			}
			next, err := d.StartQuiz(state, day, drawFrom(scope.TimedOperation.Operation()))
			if err != nil {
				return nil, ruleError(err)
			}
			if err := c.Quiz.SaveQuizStateTx(ctx, scope.Tx, scope.Occurrence.ID, scope.Actor.PlayerID, next, at); err != nil {
				return nil, err
			}
			return json.Marshal(map[string]any{"base_info": d.QuizBaseInfo(next, day)})
		})
}

// AnswerQuiz serves MID 2567 TEXT_PAPER_QUIZ_ANSWER. The fifth answer grants
// the whole paper's mana through the shared daily claim row.
func (c *Child) AnswerQuiz(ctx context.Context, actor identity.ActorContext, answerID int64, op operation.Context) (map[string]any, error) {
	if c == nil || c.ActivityID != d.TextPaperQuizActivityID || !c.mutationReady() || c.Quiz == nil {
		return nil, appevents.ErrUnavailable
	}
	parameters, err := json.Marshal(map[string]int64{"answer_id": answerID})
	if err != nil {
		return nil, err
	}
	return c.run(ctx, actor, op, quizAnswerAction, quizAnswerSchema, parameters,
		func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
			at := scope.TimedOperation.DecisionAt()
			if at.IsZero() || !scope.Occurrence.Active(at) {
				return nil, refused("the activity is not running")
			}
			day := d.Day(at)
			state, err := c.Quiz.LockQuizStateTx(ctx, scope.Tx, scope.Occurrence.ID, scope.Actor.PlayerID, d.NewQuizState(day), at)
			if err != nil {
				return nil, err
			}
			next, replyCount, mana, err := d.AnswerQuiz(state, day, answerID)
			if err != nil {
				return nil, ruleError(err)
			}
			if err := c.Quiz.SaveQuizStateTx(ctx, scope.Tx, scope.Occurrence.ID, scope.Actor.PlayerID, next, at); err != nil {
				return nil, err
			}
			base := d.QuizBaseInfo(next, day)
			base["quiz_count"] = replyCount
			reply := map[string]any{"base_info": base}
			if mana > 0 {
				result, err := c.Entitlements.ClaimTx(ctx, scope,
					appevents.Entitlement{RowID: 1, Period: appevents.GameDayPeriod(at), Choice: 1},
					func(context.Context, appevents.RewardReadScope) ([]events.RewardLine, error) {
						return []events.RewardLine{{Kind: events.RewardKindCurrency, ResourceKey: "mana", Amount: mana}}, nil
					})
				if err != nil {
					return nil, err
				}
				reply["awards"] = result.Awards
			}
			return json.Marshal(reply)
		})
}

// AnswerCvLink serves MID 2657 CV_LINK_ANSWER and grants the daily gift when
// at least activity_cv_link_gift_times answers are right.
func (c *Child) AnswerCvLink(ctx context.Context, actor identity.ActorContext, request CvLinkAnswer, op operation.Context) (map[string]any, error) {
	if c == nil || c.ActivityID != d.CvLinkActivityID || !c.mutationReady() || c.CvLink == nil {
		return nil, appevents.ErrUnavailable
	}
	parameters, err := json.Marshal(request)
	if err != nil {
		return nil, err
	}
	return c.run(ctx, actor, op, cvLinkAction, cvLinkSchema, parameters,
		func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
			at := scope.TimedOperation.DecisionAt()
			if at.IsZero() || !scope.Occurrence.Active(at) {
				return nil, refused("the activity is not running")
			}
			day := d.Day(at)
			state, err := d.ValidateCvLinkAnswer(scope.Occurrence.ID, int64(scope.Actor.PlayerID), day, request.IDs, request.Names)
			if err != nil {
				return nil, ruleError(err)
			}
			inserted, err := c.CvLink.InsertCvLinkStateTx(ctx, scope.Tx, scope.Occurrence.ID, scope.Actor.PlayerID, state, at)
			if err != nil {
				return nil, err
			}
			if !inserted {
				return nil, refused("the puzzle was already answered today")
			}
			reply := map[string]any{"base_info": d.CvLinkBaseInfo(scope.Occurrence.ID, int64(scope.Actor.PlayerID), day, state)}
			if d.CvLinkAward(state.Correct) {
				result, err := c.Entitlements.ClaimTx(ctx, scope,
					appevents.Entitlement{RowID: 1, Period: appevents.GameDayPeriod(at), Choice: 1},
					func(ctx context.Context, read appevents.RewardReadScope) ([]events.RewardLine, error) {
						return c.giftLines(ctx, read, d.CvLinkGiftID)
					})
				if err != nil {
					return nil, err
				}
				reply["awards"] = result.Awards
			}
			return json.Marshal(reply)
		})
}

func (c *Child) run(ctx context.Context, actor identity.ActorContext, op operation.Context, action, schema string, parameters json.RawMessage, body appevents.MutationBody) (map[string]any, error) {
	raw, err := c.Mutations.Run(ctx, actor, op, appevents.MutationRequest{
		ActivityID: c.ActivityID, Action: action, Parameters: parameters, ResultSchema: schema, PolicyVersion: d.PolicyID,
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

func (c *Child) giftLines(ctx context.Context, read appevents.RewardReadScope, giftID int64) ([]events.RewardLine, error) {
	if c.Gifts == nil {
		return nil, appevents.ErrUnavailable
	}
	lines, found, err := c.Gifts.GiftLinesTxAtRevision(ctx, read.Query, read.ContentRevision, giftID, read.Stream)
	if err != nil {
		return nil, err
	}
	if !found || len(lines) == 0 {
		return nil, appevents.ErrUnavailable
	}
	return lines, nil
}

// SettleMinigameTx settles nothing: every award is granted per player.
func (c *Child) SettleMinigameTx(ctx context.Context, t tx.Tx, occurrence events.Occurrence, at time.Time) error {
	if c == nil || !c.detailsReady() || t == nil || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != c.ActivityID {
		return appevents.ErrUnavailable
	}
	return nil
}

// PurgeMinigameTx deletes one bounded batch of the activity's state rows 15
// days after their occurrence settled.
func (c *Child) PurgeMinigameTx(ctx context.Context, t tx.Tx, settledBefore time.Time, limit int) (int64, error) {
	if c == nil || !c.detailsReady() || t == nil || settledBefore.IsZero() || limit <= 0 {
		return 0, appevents.ErrUnavailable
	}
	switch c.ActivityID {
	case d.NewYearBlessingActivityID:
		return c.Wishes.PurgeWishSettledTx(ctx, t, settledBefore, limit)
	case d.TextPaperQuizActivityID:
		return c.Quiz.PurgeQuizSettledTx(ctx, t, settledBefore, limit)
	case d.CvLinkActivityID:
		return c.CvLink.PurgeCvLinkSettledTx(ctx, t, settledBefore, limit)
	default:
		return 0, appevents.ErrUnavailable
	}
}

// AllowsNoAwardClaim reports the stock MID 231 shape: 1085 calls
// getActivityReward with no award id (Activity1085.lua:95).
func (c *Child) AllowsNoAwardClaim() bool {
	return c != nil && c.ActivityID == d.NewYearBlessingActivityID
}

// Module is one activity's EA-17 registration. Only 1085 owns a MID 231 claim.
func Module(child *Child) appevents.Module {
	module := appevents.Module{
		ActivityID: child.ActivityID,
		Archetype:  events.ArchetypeMinigame,
		Details:    child,
		Minigame:   child,
		Catalogue:  child,
	}
	if child.ActivityID == d.NewYearBlessingActivityID {
		module.TransactionalClaims = child
	}
	return module
}

func hasPermanentClaim(claims []appevents.Claim, tier int64) bool {
	for _, claim := range claims {
		if claim.Tier == tier && claim.Period == appevents.PermanentPeriod() {
			return true
		}
	}
	return false
}

func drawFrom(operationContext operation.Context) d.Draw {
	return func(label string, ordinal uint64) uint64 {
		derived := operationContext.Derive(label, ordinal)
		return binary.BigEndian.Uint64(derived[:8])
	}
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
	_ appevents.TransactionalDailyClaims   = (*Child)(nil)
	_ appevents.MinigameChild              = (*Child)(nil)
	_ appevents.CatalogueReadiness         = (*Child)(nil)
)
