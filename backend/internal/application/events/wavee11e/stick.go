package wavee11e

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/application/playerdirectory"
	cd "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee11e"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/mail"
	"gxb.local/backend/v2/internal/domain/modes"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/payload"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const (
	stickWordAction     = "stick-bless-word"
	stickWordSchema     = "gxb.events.wavee11e.stick_word.v1"
	stickBanAction      = "stick-bless-ban"
	stickBanSchema      = "gxb.events.wavee11e.stick_ban.v1"
	stickResetAction    = "stick-bless-reset"
	stickResetSchema    = "gxb.events.wavee11e.stick_reset.v1"
	stickBuyAction      = "stick-bless-buy"
	stickBuySchema      = "gxb.events.wavee11e.stick_buy.v1"
	stickExchangeAction = "stick-bless-exchange"
	stickExchangeSchema = "gxb.events.wavee11e.stick_exchange.v1"

	stickStatePeriod = "state"
	stickStateTier   = int64(1)
	stickCellPeriod  = "sticker"
	stickRankPeriod  = "rank"
	stickShopPeriod  = "shop"
	stickBuyPeriod   = "buy"
	stickCellBase    = int64(1000)

	// player_event_claims.choice is constrained to 1..10 (00210), so the stored
	// code is not the client's -1/0/1 status; the projection maps it back.
	stickChoiceDone = 1
	stickChoiceBan  = 2

	stickRankMailTitle  = "Stick Bless Ranking Reward"
	stickRankMailSender = "System"
	stickRankMailBody   = "Rewards for your Stick Bless ranking."
)

// SettlementMailer is the I5 settlement mail seam used by ranked settlement.
type SettlementMailer interface {
	DeliverTx(context.Context, tx.Tx, appi5.SettlementMailRequest) (mail.Record, bool, error)
}

// StickBless is activity 1138. Mutations is a pointer so composition can
// attach the shared runner after the module list exists.
type StickBless struct {
	ActivityID   int64
	Claims       Claims
	Ranks        Ranks
	Rewards      Rewards
	Profiles     Profiles
	Events       Occurrences
	Clock        Clock
	Reads        tx.Runner
	Costs        appi5.TxMaterialCostDebiter
	Mail         SettlementMailer
	Entitlements appevents.Entitlements
	Mutations    *appevents.MutationRunner
}

type stickState struct {
	Epoch     int64 `json:"epoch"`
	Point     int64 `json:"point"`
	Score     int64 `json:"score"`
	FuCount   int64 `json:"fu_count"`
	ForbitNum int64 `json:"forbit_num"`
	FreeTimes int64 `json:"free_times"`
	FreeDay   int64 `json:"free_day"`
	// The access window counts the 1138 campaign and summon drops against the
	// misc.lua daily and weekly limits (StickBlessAccessWindow.lua:75-76).
	CampaignDropCount int64 `json:"campaign_drop_count"`
	SummonDropCount   int64 `json:"summon_drop_count"`
	CampaignDropDay   int64 `json:"campaign_drop_day"`
	SummonDropWeek    int64 `json:"summon_drop_week"`
}

func (s *StickBless) ready() bool {
	return s != nil && s.ActivityID == d.ActivityStickBlessID && s.Claims != nil && s.Rewards != nil &&
		s.Profiles != nil && s.Events != nil && s.Clock != nil && s.Costs != nil &&
		s.Entitlements.Claims != nil && s.Entitlements.Grant.Grants != nil && s.Mutations != nil
}

func (s *StickBless) readReady() bool {
	return s != nil && s.ActivityID == d.ActivityStickBlessID && s.Claims != nil && s.Ranks != nil &&
		s.Profiles != nil && s.Events != nil && s.Clock != nil && s.Reads.DB != nil
}

// DetailsTx builds the MID 229 details object from indexed reads only.
func (s *StickBless) DetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	if s == nil || s.Claims == nil || q == nil || !playerID.Valid() || occurrence.ID <= 0 || at.IsZero() ||
		occurrence.ActivityID != d.ActivityStickBlessID {
		return nil, appevents.ErrUnavailable
	}
	state, err := s.loadState(ctx, q, playerID, occurrence.ID, at)
	if err != nil {
		return nil, err
	}
	statuses, err := s.loadStatuses(ctx, q, playerID, occurrence.ID, state.Epoch)
	if err != nil {
		return nil, err
	}
	counts, err := s.shopCounts(ctx, q, playerID, occurrence.ID)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"base_info":    stickBaseInfo(state),
		"sticker_list": stickStickerList(statuses),
		"buy_times":    shopBuyTimes(counts),
	}, nil
}

// ExactDetailsTx pins the details projection to the occurrence's exact
// definition revision and content.
func (s *StickBless) ExactDetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, definition appevents.DefinitionRecord, at time.Time) (map[string]any, error) {
	if definition.ContentRevision == "" {
		return nil, appevents.ErrCatalogueMissing
	}
	if err := s.CheckCatalogueTx(ctx, q, occurrence.ActivityID, definition.ContentRevision); err != nil {
		return nil, err
	}
	return s.DetailsTx(ctx, q, playerID, occurrence, at)
}

// CheckCatalogueTx validates every item the compiled board and shop can pay
// against the caller's pinned content revision.
func (s *StickBless) CheckCatalogueTx(ctx context.Context, q tx.Queryer, activityID int64, revision string) error {
	if s == nil || q == nil || activityID != d.ActivityStickBlessID || revision == "" || s.Rewards == nil {
		return appevents.ErrCatalogueMissing
	}
	seen := map[int64]bool{}
	lines := make([]events.RewardLine, 0, len(d.Stickers)+len(d.StickerShops)+1)
	add := func(itemID int64) {
		if itemID <= 0 || seen[itemID] {
			return
		}
		seen[itemID] = true
		kind := events.RewardKindItem
		if d.IsHero(itemID) {
			kind = events.RewardKindHero
		}
		lines = append(lines, events.RewardLine{Kind: kind, ItemID: itemID, Amount: 1})
	}
	for _, sticker := range d.Stickers {
		add(sticker.ItemID)
	}
	for _, row := range d.StickerShops {
		add(row.ItemID)
	}
	add(d.StickItemID)
	if err := s.Rewards.CheckRewardsTxAtRevision(ctx, q, revision, lines); err != nil {
		return appevents.ErrCatalogueMissing
	}
	return nil
}

// Word serves MID 2545 STICK_BLESS_WORD: paste one or ten characters.
func (s *StickBless) Word(ctx context.Context, actor identity.ActorContext, times int64, op operation.Context) (map[string]any, error) {
	if !s.ready() || !actor.PlayerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	if times < 1 || times > d.StickMaxSticks {
		return nil, appevents.ErrClaimMalformed
	}
	parameters, err := json.Marshal(map[string]int64{"times": times})
	if err != nil {
		return nil, err
	}
	return s.run(ctx, actor, op, stickParams{action: stickWordAction, schema: stickWordSchema, parameters: parameters},
		func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
			return s.wordBody(ctx, scope, times)
		})
}

func (s *StickBless) wordBody(ctx context.Context, scope appevents.MutationScope, times int64) (json.RawMessage, error) {
	if !scope.Occurrence.Active(scope.TimedOperation.DecisionAt()) {
		return nil, refused("the activity is not running")
	}
	state, err := s.loadState(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID, scope.TimedOperation.DecisionAt())
	if err != nil {
		return nil, err
	}
	statuses, err := s.loadStatuses(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID, state.Epoch)
	if err != nil {
		return nil, err
	}
	open := d.StickNormal(statuses)
	if len(open) == 0 {
		return nil, refused("the board needs a reset")
	}
	values := make([]uint64, 0, times)
	for index := int64(0); index < times; index++ {
		values = append(values, drawValue(scope.GrantOperation, "events.wavee11e.stick.pick/v1", uint64(index)))
	}
	picked, err := d.StickChoose(open, values, int(times))
	if err != nil {
		return nil, ruleError(err)
	}
	cost := appi5.MaterialCost{Stacks: []appi5.StackMaterialCost{{ItemID: d.StickItemID, Amount: times * d.StickStickCost}}}
	if _, err := s.Costs.DebitMaterialCostTx(ctx, scope.Tx, scope.Actor.PlayerID, cost, scope.GrantOperation); err != nil {
		return nil, err
	}
	lines := make([]events.RewardLine, 0, len(picked))
	for position, id := range picked {
		sticker, found := d.StickAward(id)
		if !found {
			return nil, appevents.ErrUnavailable
		}
		tier := state.Epoch*stickCellBase + id
		_, inserted, err := s.Claims.InsertClaimTx(ctx, scope.Tx, appevents.Claim{
			PlayerID: int64(scope.Actor.PlayerID), OccurrenceID: scope.Occurrence.ID, Tier: tier,
			Period: stickCellPeriod, Choice: stickChoiceDone, ClaimedAt: scope.TimedOperation.DecisionAt().UTC(),
			GrantReceipt: fmt.Sprintf("events:e11e:%d:%d:sticker:%d", scope.Occurrence.ID, int64(scope.Actor.PlayerID), tier),
		})
		if err != nil {
			return nil, err
		}
		if !inserted {
			return nil, refused("the character is already pasted")
		}
		kind := events.RewardKindItem
		if d.IsHero(sticker.ItemID) {
			kind = events.RewardKindHero
		}
		lines = append(lines, events.RewardLine{Kind: kind, ItemID: sticker.ItemID, Amount: sticker.ItemNum})
		_ = position
	}
	businessKey := fmt.Sprintf("events:e11e:%d:%d:stick-word:%s", scope.Occurrence.ID, int64(scope.Actor.PlayerID), scope.TimedOperation.Operation().ID.String())
	awards, err := s.Entitlements.Grant.GrantLines(ctx, scope.Tx, scope.Actor, scope.GrantOperation, &scope.Occurrence, lines, scope.ContentRevision, businessKey)
	if err != nil {
		return nil, err
	}
	points := d.StickPoints(picked)
	state.FuCount, state.ForbitNum = addFu(state.FuCount, state.ForbitNum, times)
	state.Point += points
	state.Score += points
	if err := s.saveState(ctx, scope, state); err != nil {
		return nil, err
	}
	if err := s.saveRank(ctx, scope, state.Score); err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{
		"base_info":   stickBaseInfo(state),
		"sticker_idx": int64ListAny(picked),
		"awards":      awardsAny(awards),
	})
}

func addFu(fu, forbit, times int64) (int64, int64) {
	gained := int64(0)
	fu, gained = d.StickFu(fu, times)
	return fu, forbit + gained
}

// Ban serves MID 2546 STICK_BLESS_BAN: spend one ban talisman on one cell.
func (s *StickBless) Ban(ctx context.Context, actor identity.ActorContext, index int64, op operation.Context) (map[string]any, error) {
	if !s.ready() || !actor.PlayerID.Valid() || index < 1 || index > d.StickCells {
		return nil, appevents.ErrUnavailable
	}
	parameters, err := json.Marshal(map[string]int64{"idx": index})
	if err != nil {
		return nil, err
	}
	return s.run(ctx, actor, op, stickParams{action: stickBanAction, schema: stickBanSchema, parameters: parameters},
		func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
			return s.banBody(ctx, scope, index)
		})
}

func (s *StickBless) banBody(ctx context.Context, scope appevents.MutationScope, index int64) (json.RawMessage, error) {
	if !scope.Occurrence.Active(scope.TimedOperation.DecisionAt()) {
		return nil, refused("the activity is not running")
	}
	state, err := s.loadState(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID, scope.TimedOperation.DecisionAt())
	if err != nil {
		return nil, err
	}
	if state.ForbitNum < 1 {
		return nil, refused("no ban talisman is left")
	}
	statuses, err := s.loadStatuses(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID, state.Epoch)
	if err != nil {
		return nil, err
	}
	if statuses[index] != d.StickStatusOpen {
		return nil, refused("the character is not open")
	}
	tier := state.Epoch*stickCellBase + index
	_, inserted, err := s.Claims.InsertClaimTx(ctx, scope.Tx, appevents.Claim{
		PlayerID: int64(scope.Actor.PlayerID), OccurrenceID: scope.Occurrence.ID, Tier: tier,
		Period: stickCellPeriod, Choice: stickChoiceBan, ClaimedAt: scope.TimedOperation.DecisionAt().UTC(),
		GrantReceipt: fmt.Sprintf("events:e11e:%d:%d:sticker:%d", scope.Occurrence.ID, int64(scope.Actor.PlayerID), tier),
	})
	if err != nil {
		return nil, err
	}
	if !inserted {
		return nil, refused("the character is already pasted")
	}
	state.ForbitNum--
	if err := s.saveState(ctx, scope, state); err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"base_info": stickBaseInfo(state)})
}

// Reset serves MID 2547 STICK_BLESS_RESET: a fresh board, free or for crystal.
func (s *StickBless) Reset(ctx context.Context, actor identity.ActorContext, op operation.Context) (map[string]any, error) {
	if !s.ready() || !actor.PlayerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	return s.run(ctx, actor, op, stickParams{action: stickResetAction, schema: stickResetSchema, parameters: json.RawMessage(`{}`)},
		s.resetBody)
}

func (s *StickBless) resetBody(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
	if !scope.Occurrence.Active(scope.TimedOperation.DecisionAt()) {
		return nil, refused("the activity is not running")
	}
	state, err := s.loadState(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID, scope.TimedOperation.DecisionAt())
	if err != nil {
		return nil, err
	}
	free, charged := d.StickResetCharged(state.FreeTimes)
	if charged {
		if _, err := s.Costs.DebitMaterialCostTx(ctx, scope.Tx, scope.Actor.PlayerID,
			appi5.MaterialCost{Scalars: []appi5.ScalarMaterialCost{{ResourceKey: "crystal", Amount: d.StickResetCost}}}, scope.GrantOperation); err != nil {
			return nil, err
		}
	}
	state.FreeTimes = free
	// Rule 4: every evade chance disappears once the Reward Area resets.
	state.ForbitNum = 0
	state.Epoch++
	if err := s.saveState(ctx, scope, state); err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{
		"base_info":    stickBaseInfo(state),
		"sticker_list": stickStickerList(nil),
	})
}

// Buy serves MID 2542 STICK_BLESS_BUY: five paste items for crystal.
func (s *StickBless) Buy(ctx context.Context, actor identity.ActorContext, op operation.Context) (map[string]any, error) {
	if !s.ready() || !actor.PlayerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	return s.run(ctx, actor, op, stickParams{action: stickBuyAction, schema: stickBuySchema, parameters: json.RawMessage(`{}`)},
		s.buyBody)
}

func (s *StickBless) buyBody(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
	if !scope.Occurrence.Active(scope.TimedOperation.DecisionAt()) {
		return nil, refused("the activity is not running")
	}
	counts, err := s.Claims.PlayerPeriodClaimCountsTx(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID, stickBuyPeriod, 64)
	if err != nil {
		return nil, err
	}
	ordinal := int64(0)
	for _, count := range counts {
		ordinal += count
	}
	result, err := s.Entitlements.ClaimPurchaseTx(ctx, scope, appevents.Entitlement{RowID: ordinal + 1, Period: stickBuyPeriod, Choice: 1},
		appi5.MaterialCost{Scalars: []appi5.ScalarMaterialCost{{ResourceKey: "crystal", Amount: d.StickBuyCost}}},
		func(context.Context, appevents.RewardReadScope) ([]events.RewardLine, error) {
			return []events.RewardLine{{Kind: events.RewardKindItem, ItemID: d.StickItemID, Amount: d.StickBuyNum}}, nil
		})
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"awards": awardsAny(result.Awards)})
}

// ClaimRewardTx is the MID 231 arm: 1138 exchanges one shop row for points.
func (s *StickBless) ClaimRewardTx(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest) (appevents.ClaimResult, error) {
	if !s.ready() || scope.Tx == nil || scope.Occurrence.ID <= 0 || request.ActivityID != d.ActivityStickBlessID ||
		!request.HasAward || request.Choice != 0 || len(request.ChoiceIDs) > 0 {
		return appevents.ClaimResult{}, appevents.ErrUnavailable
	}
	row, found := d.StickShopOf(request.AwardID)
	if !found {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	if !scope.Occurrence.Active(scope.TimedOperation.DecisionAt()) {
		return appevents.ClaimResult{}, refused("the activity is not running")
	}
	counts, err := s.shopCounts(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	state, err := s.loadState(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID, scope.TimedOperation.DecisionAt())
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	if err := d.StickPurchaseAllowed(row, counts[row.ID], state.Point); err != nil {
		return appevents.ClaimResult{}, ruleError(err)
	}
	next := counts[row.ID] + 1
	if err := s.saveShopCount(ctx, scope, row.ID, next); err != nil {
		return appevents.ClaimResult{}, err
	}
	state.Point -= row.Point
	if err := s.saveState(ctx, scope, state); err != nil {
		return appevents.ClaimResult{}, err
	}
	businessKey := fmt.Sprintf("events:e11e:%d:%d:stick-shop:%d:%s", scope.Occurrence.ID, int64(scope.Actor.PlayerID), row.ID, scope.TimedOperation.Operation().ID.String())
	awards, err := s.Entitlements.Grant.GrantLines(ctx, scope.Tx, scope.Actor, scope.GrantOperation, &scope.Occurrence,
		[]events.RewardLine{stickRewardLine(row.ItemID, row.ItemNum)}, scope.ContentRevision, businessKey)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	counts[row.ID]++
	return appevents.ClaimResult{Awards: awards, BaseInfo: stickBaseInfo(state), BuyTimes: countsByShop(counts)}, nil
}

// Rank serves MID 2553 STICK_BLESS_RANK.
func (s *StickBless) Rank(ctx context.Context, actor identity.ActorContext, op operation.Context) (map[string]any, error) {
	if !s.readReady() || !actor.PlayerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	at, err := s.Clock.Now(ctx)
	if err != nil {
		return nil, err
	}
	var body map[string]any
	_, err = s.Reads.Run(ctx, op, appi5.DefaultProfile(), tx.Options{Isolation: tx.RepeatableRead, ReadOnly: true}, tx.RetryPolicy{MaxAttempts: 1}, nil,
		func(ctx context.Context, scope tx.Scope) error {
			occurrence, err := s.Events.ActiveOccurrenceTx(ctx, scope.Tx, int64(actor.LogicalServerID), d.ActivityStickBlessID, at)
			if err != nil {
				return err
			}
			if occurrence == nil {
				return refused("the activity is not running")
			}
			entries, err := s.Ranks.WaveE11ERankTopTx(ctx, scope.Tx, occurrence.ID, stickRankPeriod, int(d.StickRankLimit))
			if err != nil {
				return err
			}
			players := make([]identity.PlayerID, 0, len(entries))
			for _, entry := range entries {
				players = append(players, entry.PlayerID)
			}
			profiles, err := s.Profiles.ProfilesTx(ctx, scope.Tx, players)
			if err != nil {
				return err
			}
			rankList := make([]any, 0, len(entries))
			for _, entry := range entries {
				rankList = append(rankList, stickRankCard(entry, profiles[entry.PlayerID]))
			}
			mine, found, err := s.Ranks.WaveE11ERankOfTx(ctx, scope.Tx, occurrence.ID, stickRankPeriod, actor.PlayerID)
			if err != nil {
				return err
			}
			myRank := map[string]any{"rank": int64(0), "point": int64(0)}
			if found {
				// The client shows my_rank.rank + 1 (StickBlessRankWindow.lua:55).
				myRank = map[string]any{"rank": mine.Rank - 1, "point": mine.Score}
			}
			body = map[string]any{"my_rank": myRank, "rank_list": rankList}
			return nil
		})
	if err != nil {
		return nil, err
	}
	return body, nil
}

func stickRankCard(entry appevents.RankEntry, profile playerdirectory.Profile) map[string]any {
	return map[string]any{
		"point": entry.Score,
		"player_id": map[string]any{
			"player_id": int64(entry.PlayerID), "player_name": profile.Name, "lev": profile.Level,
			"avatar_id": profile.AvatarID, "avatar_frame_id": profile.AvatarFrameID,
			"conquer_lev": profile.ConquerLevel, "conquer_loop_id": profile.ConquerLoopID,
		},
	}
}

func stickBaseInfo(state stickState) map[string]any {
	return map[string]any{
		"point": state.Point, "score": state.Score, "fu_count": state.FuCount,
		"forbit_num": state.ForbitNum, "free_times": state.FreeTimes,
		"campaign_drop_count": state.CampaignDropCount, "summon_drop_count": state.SummonDropCount,
	}
}

func stickStickerList(statuses map[int64]int) []any {
	out := make([]any, 0, len(d.Stickers))
	for _, sticker := range d.Stickers {
		out = append(out, map[string]any{"id": sticker.ID, "status": statuses[sticker.ID]})
	}
	return out
}

func shopBuyTimes(counts map[int64]int64) map[string]any {
	out := make(map[string]any, len(d.StickerShops))
	for _, row := range d.StickerShops {
		out[strconvShopID(row.ID)] = counts[row.ID]
	}
	return out
}

func countsByShop(counts map[int64]int64) map[string]int64 {
	out := make(map[string]int64, len(d.StickerShops))
	for _, row := range d.StickerShops {
		out[strconvShopID(row.ID)] = counts[row.ID]
	}
	return out
}

func strconvShopID(id int64) string {
	return fmt.Sprintf("%d", id)
}

type stickParams struct {
	action     string
	schema     string
	parameters json.RawMessage
}

func (s *StickBless) run(ctx context.Context, actor identity.ActorContext, op operation.Context, params stickParams, body appevents.MutationBody) (map[string]any, error) {
	raw, err := s.Mutations.Run(ctx, actor, op, appevents.MutationRequest{
		ActivityID: s.ActivityID, Action: params.action, Parameters: params.parameters,
		ResultSchema: params.schema, PolicyVersion: d.PolicyID,
	}, body)
	if err != nil {
		return nil, err
	}
	return decodeReply(raw)
}

func (s *StickBless) loadState(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrenceID int64, at time.Time) (stickState, error) {
	var state stickState
	claim, err := s.Claims.ClaimTx(ctx, q, int64(playerID), occurrenceID, stickStateTier, stickStatePeriod)
	if err != nil {
		return stickState{}, err
	}
	if claim != nil && len(claim.AwardBody) != 0 {
		if err := payload.Decode("player_event_claims", claim.PayloadVersion, claim.AwardBody, &state); err != nil {
			return stickState{}, err
		}
	}
	return normalizeStickState(state, modes.Day(at), modes.WeekStart(at)), nil
}

func (s *StickBless) saveState(ctx context.Context, scope appevents.MutationScope, state stickState) error {
	body, version, err := payload.Encode(normalizeStickState(state, state.FreeDay, state.SummonDropWeek))
	if err != nil {
		return err
	}
	return saveClaimBody(ctx, s.Claims, scope, stickStateTier, stickStatePeriod, 1, body, version)
}

func (s *StickBless) saveRank(ctx context.Context, scope appevents.MutationScope, score int64) error {
	if score < 0 {
		return appevents.ErrUnavailable
	}
	_, _, err := s.Claims.InsertClaimTx(ctx, scope.Tx, appevents.Claim{
		PlayerID: int64(scope.Actor.PlayerID), OccurrenceID: scope.Occurrence.ID, Tier: score + 1,
		Period: stickRankPeriod, Choice: 1, ClaimedAt: scope.TimedOperation.DecisionAt().UTC(),
		GrantReceipt: fmt.Sprintf("events:e11e:%d:%d:rank:%d", scope.Occurrence.ID, int64(scope.Actor.PlayerID), score+1),
	})
	return err
}

// loadStatuses reads the newest bounded page of cell claims and keeps the ones
// of the current board epoch. The tier is epoch*StickCellBase + sticker id, so an
// earlier reset's cells never mark the fresh board.
func (s *StickBless) loadStatuses(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrenceID, epoch int64) (map[int64]int, error) {
	statuses := make(map[int64]int, len(d.Stickers))
	claims, err := s.Claims.PlayerPeriodClaimsWithBodiesTx(ctx, q, int64(playerID), occurrenceID, stickCellPeriod, appevents.MaxClaimsLimit)
	if err != nil {
		return nil, err
	}
	for _, claim := range claims {
		if claim.Tier/stickCellBase != epoch {
			continue
		}
		index := claim.Tier % stickCellBase
		if index < 1 || index > d.StickCells {
			continue
		}
		switch claim.Choice {
		case stickChoiceDone:
			statuses[index] = d.StickStatusDone
		case stickChoiceBan:
			statuses[index] = d.StickStatusBan
		}
	}
	return statuses, nil
}

// stickRewardLine picks the wire kind of one shop row: rows 1, 2, 3, 5 and 6
// sell heroes (10001251-10001274), the rest sell stack items.
func stickRewardLine(itemID, amount int64) events.RewardLine {
	if d.IsHero(itemID) {
		return events.RewardLine{Kind: events.RewardKindHero, ItemID: itemID, Amount: amount}
	}
	return events.RewardLine{Kind: events.RewardKindItem, ItemID: itemID, Amount: amount}
}

type stickShopCount struct {
	Count int64 `json:"count"`
}

// shopCounts reads the per-row purchase counters of the shop period. The table
// has 26 rows, more than the ten values the claim choice column holds, so each
// row owns one claim whose body is the counter; the read is one bounded page.
func (s *StickBless) shopCounts(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrenceID int64) (map[int64]int64, error) {
	claims, err := s.Claims.PlayerPeriodClaimsWithBodiesTx(ctx, q, int64(playerID), occurrenceID, stickShopPeriod, appevents.MaxClaimsLimit)
	if err != nil {
		return nil, err
	}
	counts := make(map[int64]int64, len(d.StickerShops))
	for _, claim := range claims {
		if _, found := d.StickShopOf(claim.Tier); !found || len(claim.AwardBody) == 0 {
			continue
		}
		var body stickShopCount
		if err := payload.Decode("player_event_claims", claim.PayloadVersion, claim.AwardBody, &body); err != nil {
			return nil, err
		}
		counts[claim.Tier] = body.Count
	}
	return counts, nil
}

func (s *StickBless) saveShopCount(ctx context.Context, scope appevents.MutationScope, rowID, count int64) error {
	body, version, err := payload.Encode(stickShopCount{Count: count})
	if err != nil {
		return err
	}
	return saveClaimBody(ctx, s.Claims, scope, rowID, stickShopPeriod, 1, body, version)
}

const (
	CampaignDropLabel = "events.wavee11e.stick.campaign_drop/v1"
	SummonDropLabel   = "events.wavee11e.stick.summon_drop/v1"
)

// CampaignStickDropTx rolls the 1138 campaign drop of one settled campaign win
// (rolls 1) or sweep (rolls is the swept battle count) and records the daily
// counter. The campaign owner adds the returned item to its own grant plan, so
// this owner never grants into another owner's tables.
func (s *StickBless) CampaignStickDropTx(ctx context.Context, t tx.Tx, actor identity.ActorContext, boxID, rolls int64, op operation.Context, at time.Time) (int64, int64, error) {
	return s.stickDropTx(ctx, t, actor, boxID, rolls, op, at, CampaignDropLabel, true)
}

// SummonStickDropTx rolls the 1138 summon drop of one pull purchase and records
// the weekly counter.
func (s *StickBless) SummonStickDropTx(ctx context.Context, t tx.Tx, actor identity.ActorContext, boxID, rolls int64, op operation.Context, at time.Time) (int64, int64, error) {
	return s.stickDropTx(ctx, t, actor, boxID, rolls, op, at, SummonDropLabel, false)
}

func (s *StickBless) stickDropTx(ctx context.Context, t tx.Tx, actor identity.ActorContext, boxID, rolls int64, op operation.Context, at time.Time, label string, daily bool) (int64, int64, error) {
	if s == nil || s.ActivityID != d.ActivityStickBlessID || s.Claims == nil || s.Events == nil ||
		t == nil || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() || boxID <= 0 || rolls < 1 || at.IsZero() {
		return 0, 0, nil
	}
	rate, known := d.StickDropRate(boxID)
	if !known {
		return 0, 0, nil
	}
	occurrence, err := s.Events.ActiveOccurrenceTx(ctx, t, int64(actor.LogicalServerID), d.ActivityStickBlessID, at)
	if err != nil {
		return 0, 0, err
	}
	if occurrence == nil || occurrence.EndsAt != nil && !at.Before(*occurrence.EndsAt) {
		return 0, 0, nil
	}
	state, err := s.loadState(ctx, t, actor.PlayerID, occurrence.ID, at)
	if err != nil {
		return 0, 0, err
	}
	used, limit := state.SummonDropCount, d.SummonDropWeeklyLimit
	if daily {
		used, limit = state.CampaignDropCount, d.CampaignDropDailyLimit
	}
	remaining := limit - used
	if remaining <= 0 {
		return 0, 0, nil
	}
	stream := cd.NewStream(op.Derive(label, uint64(boxID)))
	count := int64(0)
	for index := int64(0); index < rolls && count < remaining; index++ {
		if d.StickDropHits(rate, stream.Uniform(uint64(d.StickDropScale))) {
			count++
		}
	}
	if count == 0 {
		return 0, 0, nil
	}
	if daily {
		state.CampaignDropCount += count
	} else {
		state.SummonDropCount += count
	}
	if err := s.saveDropState(ctx, t, actor.PlayerID, occurrence.ID, at, state); err != nil {
		return 0, 0, err
	}
	return d.StickItemID, count, nil
}

func (s *StickBless) saveDropState(ctx context.Context, t tx.Tx, playerID identity.PlayerID, occurrenceID int64, at time.Time, state stickState) error {
	body, version, err := payload.Encode(normalizeStickState(state, state.FreeDay, state.SummonDropWeek))
	if err != nil {
		return err
	}
	existing, err := s.Claims.ClaimTx(ctx, t, int64(playerID), occurrenceID, stickStateTier, stickStatePeriod)
	if err != nil {
		return err
	}
	if existing == nil {
		_, _, err = s.Claims.InsertClaimTx(ctx, t, appevents.Claim{
			PlayerID: int64(playerID), OccurrenceID: occurrenceID, Tier: stickStateTier, Period: stickStatePeriod,
			Choice: 1, ClaimedAt: at.UTC(),
			GrantReceipt: fmt.Sprintf("events:e11e:%d:%d:%s:%d", occurrenceID, int64(playerID), stickStatePeriod, stickStateTier),
			AwardBody:    body, PayloadVersion: version,
		})
		return err
	}
	existing.PayloadVersion = version
	return s.Claims.UpdateClaimReplyTx(ctx, t, *existing, body)
}

// normalizeStickState hands back one free reset on each game day (the rules
// text: one free Reward Area reset every day, diamonds from the second on).
func normalizeStickState(state stickState, day, week int64) stickState {
	if state.Epoch < 0 {
		state.Epoch = 0
	}
	if state.Point < 0 {
		state.Point = 0
	}
	if state.Score < 0 {
		state.Score = 0
	}
	if state.FuCount < 0 || state.FuCount >= d.StickBanCount {
		state.FuCount = 0
	}
	if state.ForbitNum < 0 {
		state.ForbitNum = 0
	}
	if day > 0 && state.FreeDay != day {
		state.FreeDay = day
		state.FreeTimes = 1
	}
	if state.FreeTimes < 0 {
		state.FreeTimes = 0
	}
	if day > 0 && state.CampaignDropDay != day {
		state.CampaignDropDay = day
		state.CampaignDropCount = 0
	}
	if week > 0 && state.SummonDropWeek != week {
		state.SummonDropWeek = week
		state.SummonDropCount = 0
	}
	if state.CampaignDropCount < 0 {
		state.CampaignDropCount = 0
	}
	if state.SummonDropCount < 0 {
		state.SummonDropCount = 0
	}
	return state
}

// SettleMinigameTx performs the occurrence-level minigame settlement step;
// per-player rank rewards (activity_sticker_rank.lua, ranks 1..50) are
// delivered one recipient per transaction through RankedSettler.
func (s *StickBless) SettleMinigameTx(ctx context.Context, t tx.Tx, occurrence events.Occurrence, at time.Time) error {
	if s == nil || s.ActivityID != d.ActivityStickBlessID || t == nil || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != s.ActivityID {
		return appevents.ErrUnavailable
	}
	return nil
}

// RankedPageTx reads one bounded page of ranked players up to
// StickSettlementMaxRank (50, activity_sticker_rank.lua).
func (s *StickBless) RankedPageTx(ctx context.Context, q tx.Queryer, occurrence events.Occurrence, afterRank, limit int64) ([]appevents.RankEntry, error) {
	if s == nil || s.ActivityID != d.ActivityStickBlessID || s.Ranks == nil ||
		q == nil || occurrence.ID <= 0 || afterRank < 0 || limit < 1 {
		return nil, appevents.ErrUnavailable
	}
	if afterRank >= d.StickSettlementMaxRank {
		return []appevents.RankEntry{}, nil
	}
	if remaining := d.StickSettlementMaxRank - afterRank; limit > remaining {
		limit = remaining
	}
	return s.Ranks.WaveE11ERankPageTx(ctx, q, occurrence.ID, stickRankPeriod, afterRank, limit)
}

// SettleRankedRecipientTx mails one ranked player's activity_sticker_rank.lua
// reward. The i5 source key makes reruns idempotent; the caller executes one
// recipient per transaction (EVENTS_SETTLEMENT_OVERFLOW_V1 ruling 2).
func (s *StickBless) SettleRankedRecipientTx(ctx context.Context, t tx.Tx, occurrence events.Occurrence, entry appevents.RankEntry, at time.Time) error {
	if s == nil || s.ActivityID != d.ActivityStickBlessID || s.Mail == nil ||
		t == nil || at.IsZero() || occurrence.ID <= 0 || !entry.PlayerID.Valid() || entry.Rank < 1 {
		return appevents.ErrUnavailable
	}
	reward, found := d.StickRankRewardOf(entry.Rank)
	if !found || len(reward.Items) == 0 {
		return nil
	}
	lines := make([]grant.Line, 0, len(reward.Items))
	for _, item := range reward.Items {
		lines = append(lines, grant.Line{Kind: grant.StackItem, ItemID: item.ItemID, Amount: item.ItemNum})
	}
	request := appi5.SettlementMailRequest{
		Recipient: entry.PlayerID, SourceKind: appevents.RankedSettlementMailSourceKind,
		SourceKey: appevents.RankedSettlementMailKey(occurrence.ID, entry.PlayerID),
		Title:     stickRankMailTitle, Sender: stickRankMailSender, Body: stickRankMailBody,
		PolicyVersion: appevents.SettlementPolicyVersion, Lines: lines, At: at.UTC(),
	}
	_, _, err := s.Mail.DeliverTx(ctx, t, request)
	return err
}

// PurgeMinigameTx deletes nothing: the activity keeps no state table.
func (s *StickBless) PurgeMinigameTx(context.Context, tx.Tx, time.Time, int) (int64, error) {
	return 0, nil
}

// StickModule is 1138's EA-17 registration.
func StickModule(child *StickBless) appevents.Module {
	return appevents.Module{
		ActivityID: d.ActivityStickBlessID, Archetype: events.ArchetypeMinigame,
		Details: child, Minigame: child, TransactionalClaims: child, Catalogue: child,
	}
}

var (
	_ appevents.ActivityDetailBuilder      = (*StickBless)(nil)
	_ appevents.ExactActivityDetailBuilder = (*StickBless)(nil)
	_ appevents.MinigameChild              = (*StickBless)(nil)
	_ appevents.RankedSettler              = (*StickBless)(nil)
	_ appevents.CatalogueReadiness         = (*StickBless)(nil)
	_ appevents.TransactionalClaims        = (*StickBless)(nil)
)
