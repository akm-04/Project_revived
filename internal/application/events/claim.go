package events

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/application/playerroot"
	"gxb.local/backend/v2/internal/domain/character"
	"gxb.local/backend/v2/internal/domain/events"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/payload"
	"gxb.local/backend/v2/internal/foundation/policy"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// ClaimPolicyVersion is the grant policy identity of a MID 231 claim; the
// business key is occurrence + player + tier (I11A-2 E3).
const ClaimPolicyVersion = "I11A_EVENTS_CLAIM_V1"

// ClaimPeriodPermanent is the one claim-ledger period of every event tier
// claim, permanent or timed; settlement writes the same period (E4b decision 1).
const ClaimPeriodPermanent = "permanent"

// ErrClaimRejected is every permanent MID 231 refusal (EA-7). The dispatcher
// answers it 409 with the D5 unproven code, never a 200 body.
var ErrClaimRejected = errors.New("events: claim rejected")

// ErrClaimMalformed is a claim the stock request parser accepted but the
// activity's own row set cannot express (a sub_award_id beyond the row's one
// gift). MID 231 answers it 400, like a parser refusal.
var ErrClaimMalformed = errors.New("events: malformed claim request")

func claimRejected(reason string) error {
	return fmt.Errorf("%w: %s", ErrClaimRejected, reason)
}

// ActorFence is the i5 actor fence (rank before the player root).
type ActorFence interface {
	FenceActorTx(context.Context, tx.Tx, identity.ActorContext, time.Time) error
}

// LevelReader reads the actor's level through the caller's transaction.
type LevelReader interface {
	PlayerLevelTx(context.Context, tx.Queryer, identity.PlayerID) (int64, bool, error)
}

// GrantSettler is the i5 caller-transaction settlement seam.
type GrantSettler interface {
	SettleGrantTx(context.Context, tx.Tx, identity.ActorContext, grant.Plan, operation.Context, appi5.GrantTxOptions) (appi5.GrantResult, error)
}

// ContentRevision pins the content policy version the claim grants under.
type ContentRevision interface {
	ActiveRevision(context.Context, tx.Queryer) (string, error)
}

// HeroContent resolves a hero item to its acquisition template. The hero item
// id is the content's hero table id; the same read AwardStoryPartnerTx uses.
type HeroContent interface {
	HeroNormalSummonTx(context.Context, tx.Queryer, string, int64) (character.HeroNormalSummonPolicy, error)
}

// HeroOwner is the character owner's story-award seam (used by sign-in and the
// item box for exactly this award).
type HeroOwner interface {
	LockStoryRosterTx(context.Context, tx.Tx, identity.PlayerID) error
	OwnsOriginTx(context.Context, tx.Tx, identity.PlayerID, int64) (bool, error)
	AwardStoryPartnerTx(context.Context, tx.Tx, identity.PlayerID, int64, string, operation.Context) (character.Hero, *character.CollectionAdmissionProof, error)
}

// HeroFragments is the summon owner's duplicate conversion of an owned hero.
type HeroFragments interface {
	HeroFragmentsTx(context.Context, tx.Queryer, string, int64) ([2]int64, error)
}

// HeroWire projects a granted hero into the stock award entry.
type HeroWire func(character.Hero) (map[string]any, error)

// MinigameClaim is the EA-16 child arm of MID 231: the child owns the
// activity's claim rules and grants, and answers the stock reply (awards, plus
// base_info for an activity whose client assigns the refreshed details).
type MinigameClaim interface {
	ClaimMilestone(context.Context, identity.ActorContext, int64, int64, int, operation.Context) (ClaimResult, error)
}

// DailyClaim is the MID 231 arm of a MINIGAME child whose client sends no
// award_id (the no-award event clients, ZR R18). Only such a child implements
// it; the built child's capability is the whole routing rule.
type DailyClaim interface {
	ClaimDaily(context.Context, identity.ActorContext, int64, operation.Context) (ClaimResult, error)
}

// RewardRequest is the parsed stock MID 231 request the opt-in transactional
// arm receives. HasAward describes the request shape, not a daily policy.
type RewardRequest struct {
	ActivityID int64
	AwardID    int64
	Choice     int
	HasAward   bool
	// SubAwardID is the client's optional sub_award_id on a no-award MID 231
	// request: event 1187 sends 1 (single pull) or 2 (ten pulls) with no
	// award_id (Activities.lua:145-149, Activity1187.lua:77,112).
	SubAwardID int64 `json:"sub_award_id,omitempty"`
	// ChoiceIDs is the client's optional selection list (MID 231 choice_ids).
	// An absent list omits the field, keeping the stored receipt fingerprint
	// byte-identical to a request recorded before this seam.
	ChoiceIDs []int64 `json:"choice_ids,omitempty"`
}

// TransactionalClaims is the opt-in MID 231 capability: the child owns its
// rules and effects and returns the terminal application result for the
// receipt. ClaimService runs it through MutationRunner.
type TransactionalClaims interface {
	ClaimRewardTx(context.Context, MutationScope, RewardRequest) (ClaimResult, error)
}

// TransactionalDailyClaims additionally accepts a request with no award_id.
// Only a compiled child that says so keeps the no-award wire arm.
type TransactionalDailyClaims interface {
	TransactionalClaims
	AllowsNoAwardClaim() bool
}

// ClaimService serves MID 231: one generic TIERED_CLAIM path dispatching by
// archetype (I11A_EVENTS_V1 ruling 12, EA-3, EA-7), plus one child arm per
// MINIGAME activity registered in Minigames whose module is built (EA-17).
type ClaimService struct {
	Runner    tx.Runner
	Store     Store
	Fence     ActorFence
	Players   playerroot.TxLocker
	Levels    LevelReader
	Content   ContentRevision
	Minigames map[int64]MinigameClaim
	Modules   Modules
	// Mutations runs the opt-in TransactionalClaims path in the shared order.
	Mutations MutationRunner
	ChoiceGrant
}

// ClaimResult is the stock MID 231 reply. The client indexes awards and each
// entry's table_id/item_num, plus is_partner/to_stone for hero entries
// (Activity1071.lua:190-193, SelectHeroGiftBagWindow.lua:203-207,
// SelfPlayer.lua:4366-4381). BaseInfo is the refreshed MID 229 details object a
// child activity's client assigns to its model after a claim (Activity1103.lua:279).
// SignTimes and LuckyStar are transport-only counters (I11A_EVENTS_SIX_FOUNDATION_V1
// F5); omitempty keeps an absent counter off the wire, while claimStoredReply
// separately keeps both out of the stored award_body.
type ClaimResult struct {
	Awards    []map[string]any `json:"awards"`
	BaseInfo  map[string]any   `json:"base_info,omitempty"`
	SignTimes *int64           `json:"sign_times,omitempty"`
	LuckyStar *int64           `json:"lucky_star,omitempty"`
	// GiftTimes, AwardTime and ServerTime are event 1029's online-gift
	// counters the client assigns to its model after a claim
	// (Activity1029.lua:168-169,187). They stay off the wire when absent.
	GiftTimes  *int64 `json:"gift_times,omitempty"`
	AwardTime  *int64 `json:"award_time,omitempty"`
	ServerTime *int64 `json:"server_time,omitempty"`
	// Counters are the module's declared additional top-level int64 success
	// fields. They stay off JSON here; the adapter merges validated values.
	Counters map[string]int64 `json:"-"`
	// RecordInfo is the shared {cur_num, record} draw-progress block the
	// client assigns after a pull or a guarantee claim (Activity1187.lua:131,
	// :221). It stays off the wire when absent.
	RecordInfo *RecordInfo `json:"record_info,omitempty"`
	// AwardFlags is the refreshed 1-based day vector event 1066 assigns from
	// act_info.award_flag after eating a cake (Activity1066.lua:186). The
	// adapter maps it as that one typed block; it stays off the wire when nil.
	AwardFlags []int64 `json:"award_flags,omitempty"`
	// ActivityInfo carries the refreshed details object for children whose
	// stock client assigns reply.activity_info after a claim (Activity1061.lua:233),
	// parallel to BaseInfo for 1103.
	ActivityInfo map[string]any `json:"activity_info,omitempty"`
	// PrayMsg and PrayPlayer are event 1085's blessing reply block: the client
	// passes both to NewYearBlessingWindow after the claim
	// (Activity1085.lua:105-110, NewYearBlessingWindow.lua:13-15). They stay off
	// the wire when absent.
	PrayMsg    *string `json:"pray_msg,omitempty"`
	PrayPlayer *Prayer `json:"pray_player,omitempty"`
	// WrapAwardBlock tells the MID 231 adapter to also emit reply.award =
	// {"awards": awards} for stock windows that read arg.award.awards
	// (Activity1061.lua:225-227).
	WrapAwardBlock bool `json:"wrap_award_block,omitempty"`
	// BuyTimes is the refreshed per-row purchase counter event 1144 assigns
	// from reply.buy_times (Sakura2018.lua:92-94).
	BuyTimes map[string]int64 `json:"buy_times,omitempty"`
	// NumMap and IsAwarded are event 1171's refreshed decode board and bingo
	// flags (Activity1171.lua:95-118); ScratchStatus and CardPos are event
	// 1055's refreshed scratch board (Activity1055.lua:432-434). They stay off
	// the wire when absent.
	NumMap        []int64 `json:"num_map,omitempty"`
	IsAwarded     []int64 `json:"is_awarded,omitempty"`
	ScratchStatus []int64 `json:"scratch_status,omitempty"`
	CardPos       []int64 `json:"card_pos,omitempty"`
	// ShadowMap, AwardStatus and HoleLocation are event 1070's MID 231 dig
	// reply: the 5x6 board, the current floor's special flags and the exit cell
	// the client opens its next-floor window from (StarTreasureMainWindow.lua:430-452).
	// They stay off the wire when nil.
	ShadowMap    []int64 `json:"shadow_map,omitempty"`
	AwardStatus  []int64 `json:"award_status,omitempty"`
	HoleLocation *int64  `json:"hole_location,omitempty"`
}

// Prayer is event 1085's blessing author block: the stock window reads lev,
// player_name and region, and formats the add-friend action from player_id and
// the two avatar fields (NewYearBlessingWindow.lua:31-33,49,89-94).
type Prayer struct {
	PlayerID      int64
	PlayerName    string
	Level         int64
	Region        int64
	AvatarID      int64
	AvatarFrameID int64
}

// RecordInfo is the stock draw-progress block: cur_num is the pull count
// inside the current pity window and record the unclaimed guarantee rewards.
type RecordInfo struct {
	CurNum int64 `json:"cur_num"`
	Record int64 `json:"record"`
}

// claimStoredReply is the kept player_event_claims.award_body shape. It excludes
// the transport-only counters so shared serialization cannot add keys to a
// strict-version stored payload (F5).
type claimStoredReply struct {
	Awards []map[string]any `json:"awards"`
}

func (s ClaimService) ready() bool {
	return s.Runner.DB != nil && s.Store != nil && s.Fence != nil && s.Players != nil &&
		s.Levels != nil && s.Content != nil && s.ChoiceGrant.ready()
}

// ClaimProfile is the MID 231 transaction profile, shared by the generic path
// and every child arm so one claim shape serves them all.
func ClaimProfile() tx.Profile {
	return tx.Profile{Name: "events-claim", AcquireTimeout: time.Second, LockTimeout: 2 * time.Second, StatementTimeout: 5 * time.Second, TransactionTimeout: 10 * time.Second, CleanupTimeout: time.Second, ReconcileTimeout: 2 * time.Second, OperationTimeout: 20 * time.Second}
}

// ClaimRetry is the MID 231 retry policy.
func ClaimRetry() tx.RetryPolicy {
	return tx.RetryPolicy{MaxAttempts: 6, RetryDefiniteAbort: true, DefiniteAbortBackoffBase: 20 * time.Millisecond, DefiniteAbortBackoffMax: 120 * time.Millisecond}
}

// Claim grants one tier of the server's active TIERED_CLAIM occurrence. The
// order is actor fence, player root 315, occurrence FOR SHARE 355, the
// character roster (only when the choice names a hero) and the i5 grant ranks
// 610+ (EA-9, EA-10). A repeat of the same command re-reads the stored reply.
func (s ClaimService) Claim(ctx context.Context, actor identity.ActorContext, op operation.Context, request RewardRequest) (ClaimResult, error) {
	activityID, tierID, choiceIndex := request.ActivityID, request.AwardID, request.Choice
	// A compiled module that is not served refuses every arm, fresh or replay,
	// before the transactional or legacy path reads anything.
	if s.Modules.compiledDisabled(activityID) {
		return ClaimResult{}, ErrClaimRejected
	}
	// The opt-in transactional arm is selected before the legacy readiness
	// guard: an item-only child must not depend on unused hero/level/content
	// ports.
	module := s.Modules.registeredModule(activityID)
	if module.TransactionalClaims != nil {
		if !actor.PlayerID.Valid() || op.ID.IsZero() || op.StartedAt.IsZero() || activityID <= 0 || tierID <= 0 {
			return ClaimResult{}, ErrUnavailable
		}
		return s.claimTransactional(ctx, actor, op, module, request)
	}
	// Only an opt-in child can interpret the client's selection list; silently
	// ignoring it on the legacy path would award the wrong choice.
	if len(request.ChoiceIDs) > 0 {
		return ClaimResult{}, ErrClaimMalformed
	}
	if !s.ready() || !actor.PlayerID.Valid() || op.ID.IsZero() || op.StartedAt.IsZero() || activityID <= 0 || tierID <= 0 {
		return ClaimResult{}, ErrUnavailable
	}
	// A built MINIGAME module's child owns its activity's claim rows and
	// transaction; dropping the module from the list turns this arm off too.
	// Every other activity keeps the generic TIERED_CLAIM path below.
	if child, present := s.Minigames[activityID]; present && s.Modules.Minigame(activityID) != nil {
		result, err := child.ClaimMilestone(ctx, actor, activityID, tierID, choiceIndex, op)
		if err != nil {
			return ClaimResult{}, err
		}
		if err := validateRewardCounters(result, s.Modules.rewardCounters(activityID)); err != nil {
			return ClaimResult{}, err
		}
		return result, nil
	}
	var out ClaimResult
	_, err := s.Runner.Run(ctx, op, ClaimProfile(), tx.Options{Isolation: tx.Serializable}, ClaimRetry(), nil, func(c context.Context, scope tx.Scope) error {
		if err := s.Fence.FenceActorTx(c, scope.Tx, actor, op.StartedAt); err != nil {
			return err
		}
		roots, err := s.Players.LockPlayerRootsTx(c, scope.Tx, actor.LogicalServerID, []identity.PlayerID{actor.PlayerID})
		if err != nil {
			return err
		}
		if len(roots) != 1 {
			return claimRejected("the canonical player root is unavailable")
		}
		occurrence, err := s.Store.ClaimOccurrenceTx(c, scope.Tx, int64(actor.LogicalServerID), activityID, op.StartedAt)
		if err != nil {
			return err
		}
		if occurrence == nil {
			return claimRejected("the activity is not running on this server")
		}
		locked, err := s.Store.LockOccurrenceSharedTx(c, scope.Tx, occurrence.ID)
		if err != nil {
			return err
		}
		if locked == nil {
			return claimRejected("the activity is not running on this server")
		}
		occurrence = locked
		definition, err := s.Store.DefinitionTx(c, scope.Tx, occurrence.ActivityID, occurrence.DefinitionRevision)
		if err != nil {
			return err
		}
		if definition == nil {
			return ErrUnavailable
		}
		if definition.Body.Archetype != events.ArchetypeTieredClaim {
			return claimRejected("this event archetype has no claim")
		}
		tier, found := findTier(definition.Body, tierID)
		if !found {
			return claimRejected("the tier does not exist")
		}
		resolvedChoice, err := resolveChoice(tier, choiceIndex)
		if err != nil {
			return err
		}
		claim := Claim{
			PlayerID: int64(actor.PlayerID), OccurrenceID: occurrence.ID, Tier: tierID,
			Period: ClaimPeriodPermanent, Choice: resolvedChoice, ClaimedAt: op.StartedAt.UTC(),
			GrantReceipt: claimBusinessKey(occurrence.ID, int64(actor.PlayerID), tierID),
		}
		stored, inserted, err := s.Store.InsertClaimTx(c, scope.Tx, claim)
		if err != nil {
			return err
		}
		if !inserted {
			return replayStoredClaim(stored, resolvedChoice, &out)
		}
		if !locked.Active(op.StartedAt) {
			return claimRejected("the activity is not open for claims")
		}
		level, foundLevel, err := s.Levels.PlayerLevelTx(c, scope.Tx, actor.PlayerID)
		if err != nil {
			return err
		}
		if !foundLevel || level < tier.Requirement.Value {
			return claimRejected("the player level requirement is not met")
		}
		var revision string
		op, revision, err = PinContentRevision(c, op, s.Content, scope.Tx)
		if err != nil {
			return err
		}
		awards, err := s.Grant(c, scope.Tx, actor, op, occurrence, tier, resolvedChoice, revision)
		if err != nil {
			return err
		}
		out = ClaimResult{Awards: awards}
		body, version, err := payload.Encode(claimStoredReply{Awards: awards})
		if err != nil {
			return err
		}
		claim.PayloadVersion = version
		return s.Store.UpdateClaimReplyTx(c, scope.Tx, claim, body)
	})
	if err != nil {
		return ClaimResult{}, err
	}
	return out, nil
}

// DailyClaimAvailable reports whether a registered MINIGAME child owns the
// no-award MID 231 request of this activity. The dispatcher asks this instead
// of keeping a second activity-id list; a removed module still answers through
// ClaimDaily's own refusal.
func (s ClaimService) DailyClaimAvailable(activityID int64) bool {
	if child, present := s.Minigames[activityID]; present {
		if _, daily := child.(DailyClaim); daily {
			return true
		}
	}
	module := s.Modules.registeredModule(activityID)
	if module.TransactionalClaims == nil {
		return false
	}
	daily, ok := module.TransactionalClaims.(TransactionalDailyClaims)
	return ok && daily.AllowsNoAwardClaim()
}

// ClaimDaily serves a no-tier MID 231 request. The built child that owns the
// activity decides whether it accepts a missing award_id; an unbuilt module or
// a child without the no-award arm still refuses. The child owns its own
// transaction and readiness, so the generic tier-path dependencies are not
// required here.
func (s ClaimService) ClaimDaily(ctx context.Context, actor identity.ActorContext, op operation.Context, activityID int64) (ClaimResult, error) {
	if activityID <= 0 {
		return ClaimResult{}, ErrClaimMalformed
	}
	if s.Modules.compiledDisabled(activityID) {
		return ClaimResult{}, ErrClaimRejected
	}
	if module := s.Modules.registeredModule(activityID); module.TransactionalClaims != nil {
		daily, ok := module.TransactionalClaims.(TransactionalDailyClaims)
		if !ok || !daily.AllowsNoAwardClaim() {
			return ClaimResult{}, ErrClaimRejected
		}
		return s.claimTransactional(ctx, actor, op, module, RewardRequest{ActivityID: activityID, HasAward: false})
	}
	child, present := s.Minigames[activityID]
	if !present || s.Modules.Minigame(activityID) == nil {
		return ClaimResult{}, ErrClaimRejected
	}
	daily, ok := child.(DailyClaim)
	if !ok {
		return ClaimResult{}, ErrClaimRejected
	}
	result, err := daily.ClaimDaily(ctx, actor, activityID, op)
	if err != nil {
		return ClaimResult{}, err
	}
	if err := validateRewardCounters(result, s.Modules.rewardCounters(activityID)); err != nil {
		return ClaimResult{}, err
	}
	return result, nil
}

// ClaimDraw serves a no-tier MID 231 request that carries sub_award_id, the
// event 1187 single/ten pull selector. Only a transactional daily child may
// own it; the request stays award-less so the draw and the guarantee gift
// remain distinguishable.
func (s ClaimService) ClaimDraw(ctx context.Context, actor identity.ActorContext, op operation.Context, activityID, subAwardID int64) (ClaimResult, error) {
	if activityID <= 0 || subAwardID <= 0 {
		return ClaimResult{}, ErrClaimMalformed
	}
	if s.Modules.compiledDisabled(activityID) {
		return ClaimResult{}, ErrClaimRejected
	}
	module := s.Modules.registeredModule(activityID)
	if module.TransactionalClaims == nil {
		return ClaimResult{}, ErrClaimRejected
	}
	daily, ok := module.TransactionalClaims.(TransactionalDailyClaims)
	if !ok || !daily.AllowsNoAwardClaim() {
		return ClaimResult{}, ErrClaimRejected
	}
	return s.claimTransactional(ctx, actor, op, module, RewardRequest{ActivityID: activityID, HasAward: false, SubAwardID: subAwardID})
}

// claimTransactional runs one opt-in child through the shared mutation runtime
// and decodes the terminal application snapshot it stored.
func (s ClaimService) claimTransactional(ctx context.Context, actor identity.ActorContext, op operation.Context, module Module, request RewardRequest) (ClaimResult, error) {
	if !s.Mutations.ready() {
		return ClaimResult{}, ErrUnavailable
	}
	parameters, err := json.Marshal(request)
	if err != nil {
		return ClaimResult{}, err
	}
	mutation := MutationRequest{ActivityID: request.ActivityID, Action: mutationActionClaim, Parameters: parameters,
		ResultSchema: claimSnapshotSchema, PolicyVersion: ClaimPolicyVersion}
	raw, err := s.Mutations.Run(ctx, actor, op, mutation, func(c context.Context, scope MutationScope) (json.RawMessage, error) {
		result, err := module.TransactionalClaims.ClaimRewardTx(c, scope, request)
		if err != nil {
			return nil, err
		}
		if err := validateRewardCounters(result, module.RewardCounters); err != nil {
			return nil, err
		}
		return encodeClaimSnapshot(result)
	})
	if err != nil {
		return ClaimResult{}, err
	}
	result, err := decodeClaimSnapshot(raw)
	if err != nil {
		return ClaimResult{}, err
	}
	// The snapshot may come from any terminal path (fresh, collision replay or
	// UNKNOWN reconciliation); validate it against the current declarations so
	// a removed or reserved counter can never reach the adapter.
	if err := validateRewardCounters(result, module.RewardCounters); err != nil {
		return ClaimResult{}, err
	}
	return result, nil
}

// PinContentRevision binds the active content revision to the operation, once
// per operation; MID 231, settlement and every MINIGAME child share it (I11A-2 E4c).
func PinContentRevision(ctx context.Context, op operation.Context, content ContentRevision, query tx.Queryer) (operation.Context, string, error) {
	revision, pinned := op.Policies.Get("content")
	if pinned {
		return op, revision, nil
	}
	revision, err := content.ActiveRevision(ctx, query)
	if err != nil {
		return op, "", err
	}
	op.Policies, err = policy.NewSet(append(op.Policies.Refs(), policy.Ref{Name: "content", Version: revision})...)
	return op, revision, err
}

func replayStoredClaim(stored Claim, choiceIndex int, out *ClaimResult) error {
	if stored.Choice != choiceIndex {
		return claimRejected("the tier is already claimed with another choice")
	}
	if len(stored.AwardBody) == 0 {
		return claimRejected("the tier is already claimed")
	}
	var reply claimStoredReply
	if err := payload.Decode("player_event_claims", stored.PayloadVersion, stored.AwardBody, &reply); err != nil {
		return err
	}
	out.Awards = reply.Awards
	return nil
}

// resolveChoice maps the stock sub_award_id to a choice: absent or zero means
// the only choice of a one-choice tier (Activities.lua:132-150; the 1071 window
// calls getActivityReward2, Activity1071.lua:190).
func resolveChoice(tier events.Tier, requested int) (int, error) {
	if requested == 0 {
		if len(tier.Choices) == 1 {
			return 1, nil
		}
		return 0, claimRejected("the choice is required")
	}
	if requested < 0 || requested > len(tier.Choices) {
		return 0, claimRejected("the choice does not exist")
	}
	return requested, nil
}

func findTier(definition events.Definition, tierID int64) (events.Tier, bool) {
	for _, tier := range definition.Tiers {
		if tier.ID == tierID {
			return tier, true
		}
	}
	return events.Tier{}, false
}

func claimBusinessKey(occurrenceID, playerID, tierID int64) string {
	return "event:" + strconv.FormatInt(occurrenceID, 10) + ":" + strconv.FormatInt(playerID, 10) + ":" + strconv.FormatInt(tierID, 10)
}
