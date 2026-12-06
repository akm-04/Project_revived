// Package wavee11e applies the two Wave E11E activities on the shared event
// foundation: 1070 Star Treasure Hunt (MIDs 1296-1300 plus its MID 231 dig) and
// 1138 Stick Bless (MIDs 2542/2545/2546/2547/2553 plus its MID 231 exchange).
// Every mutation runs through the shared MutationRunner, so the operation
// receipt, the exact definition revision and the pinned catalogue answer a
// replay before any rule runs. State, board cells, records, points and the rank
// rows all live in the shared claim ledger, so the wave adds no migration.
package wavee11e

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/application/playerdirectory"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee11e"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/payload"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const (
	starDigAction     = "star-treasure-dig"
	starDigSchema     = "gxb.events.wavee11e.star_dig.v1"
	starNextAction    = "star-treasure-next"
	starNextSchema    = "gxb.events.wavee11e.star_next.v1"
	starBuyAction     = "star-treasure-buy"
	starBuySchema     = "gxb.events.wavee11e.star_buy.v1"
	starRestartAction = "star-treasure-restart"
	starRestartSchema = "gxb.events.wavee11e.star_restart.v1"

	starStatePeriod  = "state"
	starStateTier    = int64(1)
	starRecordPeriod = "record"
	starBuyPeriod    = "buy"
)

// Claims is the shared claim-ledger writer one activity needs.
type Claims interface {
	ClaimTx(context.Context, tx.Queryer, int64, int64, int64, string) (*appevents.Claim, error)
	InsertClaimTx(context.Context, tx.Tx, appevents.Claim) (appevents.Claim, bool, error)
	UpdateClaimReplyTx(context.Context, tx.Tx, appevents.Claim, json.RawMessage) error
	PlayerPeriodClaimCountsTx(context.Context, tx.Queryer, int64, int64, string, int) (map[int64]int64, error)
	PlayerPeriodClaimsWithBodiesTx(context.Context, tx.Queryer, int64, int64, string, int) ([]appevents.Claim, error)
}

// Records reads the stored record bodies of one occurrence.
type Records interface {
	PlayerPeriodClaimsWithBodiesTx(context.Context, tx.Queryer, int64, int64, string, int) ([]appevents.Claim, error)
	OccurrencePeriodClaimsWithBodiesTx(context.Context, tx.Queryer, int64, string, int) ([]appevents.Claim, error)
}

// Ranks reads the occurrence rank rows the 2553 board and settlement use.
type Ranks interface {
	WaveE11ERankTopTx(context.Context, tx.Queryer, int64, string, int) ([]appevents.RankEntry, error)
	WaveE11ERankPageTx(context.Context, tx.Queryer, int64, string, int64, int64) ([]appevents.RankEntry, error)
	WaveE11ERankOfTx(context.Context, tx.Queryer, int64, string, identity.PlayerID) (appevents.RankEntry, bool, error)
}

// Rewards checks compiled reward lines against the caller-pinned content.
type Rewards interface {
	CheckRewardsTxAtRevision(context.Context, tx.Queryer, string, []events.RewardLine) error
}

// Profiles reads the canonical player directory cards of the rank rows.
type Profiles interface {
	ProfilesTx(context.Context, tx.Queryer, []identity.PlayerID) (map[identity.PlayerID]playerdirectory.Profile, error)
}

// Occurrences reads the running occurrence of one compiled activity.
type Occurrences interface {
	ActiveOccurrenceTx(context.Context, tx.Queryer, int64, int64, time.Time) (*events.Occurrence, error)
}

// Clock reads PostgreSQL authoritative time for the read-only routes.
type Clock interface {
	Now(context.Context) (time.Time, error)
}

// StarTreasure is activity 1070. Mutations is a pointer so composition can
// attach the shared runner after the module list exists.
type StarTreasure struct {
	ActivityID   int64
	Claims       Claims
	Records      Records
	Rewards      Rewards
	Profiles     Profiles
	Events       Occurrences
	Clock        Clock
	Reads        tx.Runner
	Costs        appi5.TxMaterialCostDebiter
	Entitlements appevents.Entitlements
	Mutations    *appevents.MutationRunner
}

type starState struct {
	CurrentFloor int64   `json:"current_floor"`
	MaxFloor     int64   `json:"max_floor"`
	ShadowMap    []int64 `json:"shadow_map"`
	AwardStatus  []int64 `json:"award_status"`
	Pity         int64   `json:"pity"`
	RecordTier   int64   `json:"record_tier"`
	DigTier      int64   `json:"dig_tier"`
}

type starRecordBody struct {
	Floor   int64            `json:"floor"`
	ShowLog bool             `json:"show_log"`
	Awards  []map[string]any `json:"awards"`
}

func (s *StarTreasure) ready() bool {
	return s != nil && s.ActivityID == d.ActivityStarTreasureID && s.Claims != nil && s.Records != nil &&
		s.Rewards != nil && s.Profiles != nil && s.Events != nil && s.Clock != nil && s.Costs != nil &&
		s.Entitlements.Claims != nil && s.Entitlements.Grant.Grants != nil && s.Mutations != nil
}

func (s *StarTreasure) readReady() bool {
	return s != nil && s.ActivityID == d.ActivityStarTreasureID && s.Claims != nil && s.Records != nil &&
		s.Profiles != nil && s.Events != nil && s.Clock != nil && s.Reads.DB != nil
}

// DetailsTx builds the MID 229 details object from indexed reads only.
func (s *StarTreasure) DetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	if s == nil || s.Claims == nil || q == nil || !playerID.Valid() || occurrence.ID <= 0 || at.IsZero() ||
		occurrence.ActivityID != d.ActivityStarTreasureID {
		return nil, appevents.ErrUnavailable
	}
	state, err := s.loadState(ctx, q, playerID, occurrence.ID)
	if err != nil {
		return nil, err
	}
	return starDetails(state), nil
}

// ExactDetailsTx pins the details projection to the occurrence's exact
// definition revision and content.
func (s *StarTreasure) ExactDetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, definition appevents.DefinitionRecord, at time.Time) (map[string]any, error) {
	if definition.ContentRevision == "" {
		return nil, appevents.ErrCatalogueMissing
	}
	if err := s.CheckCatalogueTx(ctx, q, occurrence.ActivityID, definition.ContentRevision); err != nil {
		return nil, err
	}
	return s.DetailsTx(ctx, q, playerID, occurrence, at)
}

// CheckCatalogueTx validates every reward line the compiled floors can pay
// against the caller's pinned content revision. It never reads the active one.
func (s *StarTreasure) CheckCatalogueTx(ctx context.Context, q tx.Queryer, activityID int64, revision string) error {
	if s == nil || q == nil || activityID != d.ActivityStarTreasureID || revision == "" || s.Rewards == nil {
		return appevents.ErrCatalogueMissing
	}
	lines := starCatalogueLines()
	if err := s.Rewards.CheckRewardsTxAtRevision(ctx, q, revision, lines); err != nil {
		if errors.Is(err, appevents.ErrCatalogueMissing) {
			return err
		}
		return appevents.ErrCatalogueMissing
	}
	return nil
}

func starCatalogueLines() []events.RewardLine {
	seen := map[int64]bool{}
	lines := make([]events.RewardLine, 0, 64)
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
	for _, floor := range d.StarFloors {
		for _, special := range floor.Specials {
			add(special.ItemID)
		}
	}
	for _, pool := range [][]d.StarDrop{
		d.StarNormalDrops1, d.StarSuperDrops1, d.StarNormalDrops2, d.StarSuperDrops2, d.StarNormalDrops3, d.StarSuperDrops3,
	} {
		for _, drop := range pool {
			add(drop.ItemID)
		}
	}
	for _, item := range d.StarItems {
		add(item.ItemID)
	}
	for _, shop := range d.StarShops {
		add(shop.ItemID)
	}
	return lines
}

// Info serves MID 1296 STAR_TREASURE_INFO: reply.details carries the board.
func (s *StarTreasure) Info(ctx context.Context, actor identity.ActorContext, op operation.Context) (map[string]any, error) {
	if !s.readReady() || !actor.PlayerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	at, err := s.Clock.Now(ctx)
	if err != nil {
		return nil, err
	}
	var details map[string]any
	_, err = s.Reads.Run(ctx, op, appi5.DefaultProfile(), tx.Options{Isolation: tx.RepeatableRead, ReadOnly: true}, tx.RetryPolicy{MaxAttempts: 1}, nil,
		func(ctx context.Context, scope tx.Scope) error {
			occurrence, err := s.Events.ActiveOccurrenceTx(ctx, scope.Tx, int64(actor.LogicalServerID), d.ActivityStarTreasureID, at)
			if err != nil {
				return err
			}
			if occurrence == nil {
				return refused("the activity is not running")
			}
			state, err := s.loadState(ctx, scope.Tx, actor.PlayerID, occurrence.ID)
			if err != nil {
				return err
			}
			details = starDetails(state)
			return nil
		})
	if err != nil {
		return nil, err
	}
	return map[string]any{"details": details}, nil
}

// Record serves MID 1300 STAR_TREASURE_RECORD.
func (s *StarTreasure) Record(ctx context.Context, actor identity.ActorContext, floor int64, op operation.Context) (map[string]any, error) {
	if !s.readReady() || !actor.PlayerID.Valid() || floor < 0 || floor > d.StarTreasureMaxFloor {
		return nil, appevents.ErrUnavailable
	}
	at, err := s.Clock.Now(ctx)
	if err != nil {
		return nil, err
	}
	self := []any{}
	world := []any{}
	_, err = s.Reads.Run(ctx, op, appi5.DefaultProfile(), tx.Options{Isolation: tx.RepeatableRead, ReadOnly: true}, tx.RetryPolicy{MaxAttempts: 1}, nil,
		func(ctx context.Context, scope tx.Scope) error {
			occurrence, err := s.Events.ActiveOccurrenceTx(ctx, scope.Tx, int64(actor.LogicalServerID), d.ActivityStarTreasureID, at)
			if err != nil {
				return err
			}
			if occurrence == nil {
				return refused("the activity is not running")
			}
			self, err = s.selfRecords(ctx, scope.Tx, actor.PlayerID, occurrence.ID, floor)
			if err != nil {
				return err
			}
			world, err = s.worldRecords(ctx, scope.Tx, occurrence, floor)
			return err
		})
	if err != nil {
		return nil, err
	}
	return map[string]any{"floor": floor, "self_record": self, "world_record": world}, nil
}

func (s *StarTreasure) selfRecords(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrenceID, floor int64) ([]any, error) {
	claims, err := s.Records.PlayerPeriodClaimsWithBodiesTx(ctx, q, int64(playerID), occurrenceID, starRecordPeriod, appevents.MaxClaimsLimit)
	if err != nil {
		return nil, err
	}
	grouped := map[int64][]map[string]any{}
	for _, claim := range claims {
		body, err := decodeStarRecord(claim)
		if err != nil {
			return nil, err
		}
		if floor > 0 && body.Floor != floor {
			continue
		}
		grouped[body.Floor] = append(grouped[body.Floor], body.Awards...)
	}
	floors := make([]int64, 0, len(grouped))
	for value := range grouped {
		floors = append(floors, value)
	}
	sort.Slice(floors, func(left, right int) bool { return floors[left] < floors[right] })
	out := make([]any, 0, len(floors))
	for _, value := range floors {
		out = append(out, map[string]any{"floor": value, "awards": awardsAny(grouped[value])})
	}
	return out, nil
}

func (s *StarTreasure) worldRecords(ctx context.Context, q tx.Queryer, occurrence *events.Occurrence, floor int64) ([]any, error) {
	claims, err := s.Records.OccurrencePeriodClaimsWithBodiesTx(ctx, q, occurrence.ID, starRecordPeriod, d.StarTreasureRecordLimit)
	if err != nil {
		return nil, err
	}
	players := make([]identity.PlayerID, 0, len(claims))
	seen := map[int64]bool{}
	for _, claim := range claims {
		if !seen[claim.PlayerID] {
			seen[claim.PlayerID] = true
			players = append(players, identity.PlayerID(claim.PlayerID))
		}
	}
	profiles, err := s.Profiles.ProfilesTx(ctx, q, players)
	if err != nil {
		return nil, err
	}
	out := make([]any, 0, len(claims))
	for _, claim := range claims {
		body, err := decodeStarRecord(claim)
		if err != nil {
			return nil, err
		}
		if !body.ShowLog || (floor > 0 && body.Floor != floor) {
			continue
		}
		profile := profiles[identity.PlayerID(claim.PlayerID)]
		out = append(out, map[string]any{
			"floor": body.Floor, "awards": awardsAny(body.Awards),
			"player_info": map[string]any{
				"player_id": int64(profile.PlayerID), "player_name": profile.Name, "region": occurrence.LogicalServerID,
				"avatar_id": profile.AvatarID, "avatar_frame_id": profile.AvatarFrameID,
			},
		})
	}
	return out, nil
}

func decodeStarRecord(claim appevents.Claim) (starRecordBody, error) {
	var body starRecordBody
	if len(claim.AwardBody) == 0 {
		return body, nil
	}
	if err := payload.Decode("player_event_claims", claim.PayloadVersion, claim.AwardBody, &body); err != nil {
		return body, err
	}
	return body, nil
}

// ClaimRewardTx is the MID 231 arm: 1070 explores one cell or area with the
// selected tool. The ClaimService runs it inside the shared MutationRunner, so
// the receipt answers a replay before this body runs.
func (s *StarTreasure) ClaimRewardTx(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest) (appevents.ClaimResult, error) {
	if !s.ready() || scope.Tx == nil || scope.Occurrence.ID <= 0 || request.ActivityID != d.ActivityStarTreasureID ||
		!request.HasAward || len(request.ChoiceIDs) > 0 {
		return appevents.ClaimResult{}, appevents.ErrUnavailable
	}
	// The stock 1070 client sends the board cell as MID 231 sub_award_id, which
	// the dispatcher hands over as the request choice (StarTreasureMainWindow.lua:418).
	return s.dig(ctx, scope, request.AwardID, int64(request.Choice))
}

func (s *StarTreasure) dig(ctx context.Context, scope appevents.MutationScope, itemID, location int64) (appevents.ClaimResult, error) {
	at := scope.TimedOperation.DecisionAt()
	if !scope.Occurrence.Active(at) {
		return appevents.ClaimResult{}, refused("the activity is not running")
	}
	item, found := d.StarItemOf(itemID)
	if !found || location < 1 || location > d.StarTreasureCells {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	area, err := d.StarArea(item.Type, location)
	if err != nil {
		return appevents.ClaimResult{}, ruleError(err)
	}
	state, err := s.loadState(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	if state.ShadowMap[location-1] != 0 {
		return appevents.ClaimResult{}, refused("the cell is already explored")
	}
	if _, err := s.Costs.DebitMaterialCostTx(ctx, scope.Tx, scope.Actor.PlayerID,
		appi5.MaterialCost{Stacks: []appi5.StackMaterialCost{{ItemID: item.ItemID, Amount: 1}}}, scope.GrantOperation); err != nil {
		return appevents.ClaimResult{}, err
	}
	floor, _ := d.StarFloorOf(state.CurrentFloor)
	awards := make([]map[string]any, 0, len(area))
	holeLocation := int64(0)
	for _, cell := range area {
		if state.ShadowMap[cell-1] != 0 {
			continue
		}
		outcome := d.StarRoll(floor, drawValue(scope.GrantOperation, "events.wavee11e.star.cell/v1", uint64(cell)))
		switch {
		case outcome.Exit:
			state.ShadowMap[cell-1] = -1
			holeLocation = cell
			break
		case outcome.Special > 0:
			state.ShadowMap[cell-1] = 1
			special := floor.Specials[outcome.Special-1]
			if state.AwardStatus[outcome.Special-1] == 0 {
				state.AwardStatus[outcome.Special-1] = 1
				granted, err := s.grantLine(ctx, scope, events.RewardLine{Kind: events.RewardKindItem, ItemID: special.ItemID, Amount: special.Num},
					fmt.Sprintf("star-special-%d-%d", state.CurrentFloor, special.ItemID))
				if err != nil {
					return appevents.ClaimResult{}, err
				}
				awards = append(awards, granted...)
				if err := s.appendRecord(ctx, scope, &state, starRecordBody{
					Floor: state.CurrentFloor, ShowLog: special.ShowLog, Awards: awarded(granted),
				}); err != nil {
					return appevents.ClaimResult{}, err
				}
			}
		case outcome.Normal:
			state.ShadowMap[cell-1] = 1
			drop, err := s.normalDrop(scope, floor, &state)
			if err != nil {
				return appevents.ClaimResult{}, err
			}
			line := events.RewardLine{Kind: events.RewardKindItem, ItemID: drop.ItemID, Amount: drop.Amount}
			if d.IsHero(drop.ItemID) {
				line = events.RewardLine{Kind: events.RewardKindHero, ItemID: drop.ItemID, Amount: 1}
			}
			granted, err := s.grantLine(ctx, scope, line, fmt.Sprintf("star-normal-%d-%d", state.CurrentFloor, cell))
			if err != nil {
				return appevents.ClaimResult{}, err
			}
			awards = append(awards, granted...)
		default:
			state.ShadowMap[cell-1] = 1
		}
		if holeLocation != 0 {
			break
		}
	}
	state.DigTier++
	if err := s.saveState(ctx, scope, state); err != nil {
		return appevents.ClaimResult{}, err
	}
	result := appevents.ClaimResult{Awards: awards, ShadowMap: state.ShadowMap, AwardStatus: state.AwardStatus}
	if holeLocation > 0 {
		result.HoleLocation = &holeLocation
	}
	return result, nil
}

func (s *StarTreasure) normalDrop(scope appevents.MutationScope, floor d.StarFloor, state *starState) (d.StarDrop, error) {
	chance := d.StarSuperChance(state.Pity)
	roll := drawValue(scope.GrantOperation, "events.wavee11e.star.super/v1", uint64(state.CurrentFloor))
	super := chance > 0 && int64(roll%uint64(d.StarTreasureRateBase)) < chance
	pool := d.StarNormalPool(state.CurrentFloor)
	if super {
		pool = d.StarSuperPool(state.CurrentFloor)
	}
	drop, err := d.StarDrawDrop(pool, drawValue(scope.GrantOperation, "events.wavee11e.star.drop/v1", uint64(state.CurrentFloor)))
	if err != nil {
		return d.StarDrop{}, ruleError(err)
	}
	if super {
		state.Pity = 0
	} else {
		state.Pity++
	}
	return drop, nil
}

func (s *StarTreasure) grantLine(ctx context.Context, scope appevents.MutationScope, line events.RewardLine, label string) ([]map[string]any, error) {
	businessKey := fmt.Sprintf("events:e11e:%d:%d:%s:%s", scope.Occurrence.ID, int64(scope.Actor.PlayerID), label, scope.TimedOperation.Operation().ID.String())
	return s.Entitlements.Grant.GrantLines(ctx, scope.Tx, scope.Actor, scope.GrantOperation, &scope.Occurrence,
		[]events.RewardLine{line}, scope.ContentRevision, businessKey)
}

func (s *StarTreasure) appendRecord(ctx context.Context, scope appevents.MutationScope, state *starState, body starRecordBody) error {
	if len(body.Awards) == 0 {
		return nil
	}
	state.RecordTier++
	encoded, err := json.Marshal(body)
	if err != nil {
		return err
	}
	_, _, err = s.Claims.InsertClaimTx(ctx, scope.Tx, appevents.Claim{
		PlayerID: int64(scope.Actor.PlayerID), OccurrenceID: scope.Occurrence.ID, Tier: state.RecordTier,
		Period: starRecordPeriod, Choice: int(body.Floor), ClaimedAt: scope.TimedOperation.DecisionAt().UTC(),
		GrantReceipt: fmt.Sprintf("events:e11e:%d:%d:record:%d", scope.Occurrence.ID, int64(scope.Actor.PlayerID), state.RecordTier),
		AwardBody:    encoded, PayloadVersion: 1,
	})
	return err
}

// Next serves MID 1297 STAR_TREASURE_NEXT: the client enters the exit cell.
func (s *StarTreasure) Next(ctx context.Context, actor identity.ActorContext, location int64, op operation.Context) (map[string]any, error) {
	if !s.ready() || !actor.PlayerID.Valid() || location < 1 || location > d.StarTreasureCells {
		return nil, appevents.ErrUnavailable
	}
	parameters, err := json.Marshal(map[string]int64{"location": location})
	if err != nil {
		return nil, err
	}
	return s.run(ctx, actor, op, apparams{action: starNextAction, schema: starNextSchema, parameters: parameters},
		func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
			return s.nextBody(ctx, scope, location)
		})
}

func (s *StarTreasure) nextBody(ctx context.Context, scope appevents.MutationScope, location int64) (json.RawMessage, error) {
	if !scope.Occurrence.Active(scope.TimedOperation.DecisionAt()) {
		return nil, refused("the activity is not running")
	}
	state, err := s.loadState(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID)
	if err != nil {
		return nil, err
	}
	if state.ShadowMap[location-1] != -1 {
		return nil, refused("the cell is not the exit")
	}
	next, maximum, err := d.StarNextFloor(state.CurrentFloor, state.MaxFloor)
	if err != nil {
		return nil, ruleError(err)
	}
	state.CurrentFloor, state.MaxFloor = next, maximum
	state.ShadowMap = make([]int64, d.StarTreasureCells)
	state.AwardStatus = make([]int64, len(starFloorSpecials(next)))
	if err := s.saveState(ctx, scope, state); err != nil {
		return nil, err
	}
	return json.Marshal(starReply(state))
}

// Restart serves MID 1299 STAR_TREASURE_RESTART: a fresh board at floor one.
func (s *StarTreasure) Restart(ctx context.Context, actor identity.ActorContext, op operation.Context) (map[string]any, error) {
	if !s.ready() || !actor.PlayerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	return s.run(ctx, actor, op, apparams{action: starRestartAction, schema: starRestartSchema, parameters: json.RawMessage(`{}`)},
		s.restartBody)
}

func (s *StarTreasure) restartBody(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
	if !scope.Occurrence.Active(scope.TimedOperation.DecisionAt()) {
		return nil, refused("the activity is not running")
	}
	state, err := s.loadState(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID)
	if err != nil {
		return nil, err
	}
	state.CurrentFloor = 1
	state.ShadowMap = make([]int64, d.StarTreasureCells)
	state.AwardStatus = make([]int64, len(starFloorSpecials(1)))
	if err := s.saveState(ctx, scope, state); err != nil {
		return nil, err
	}
	return json.Marshal(starReply(state))
}

// Buy serves MID 1298 STAR_TREASURE_BUY: one shop row for crystal.
func (s *StarTreasure) Buy(ctx context.Context, actor identity.ActorContext, shopID int64, op operation.Context) (map[string]any, error) {
	if !s.ready() || !actor.PlayerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	row, found := d.StarShopOf(shopID)
	if !found {
		return nil, appevents.ErrClaimMalformed
	}
	parameters, err := json.Marshal(map[string]int64{"id": shopID})
	if err != nil {
		return nil, err
	}
	return s.run(ctx, actor, op, apparams{action: starBuyAction, schema: starBuySchema, parameters: parameters},
		func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
			return s.buyBody(ctx, scope, row)
		})
}

func (s *StarTreasure) buyBody(ctx context.Context, scope appevents.MutationScope, row d.StarShop) (json.RawMessage, error) {
	if !scope.Occurrence.Active(scope.TimedOperation.DecisionAt()) {
		return nil, refused("the activity is not running")
	}
	counts, err := s.Claims.PlayerPeriodClaimCountsTx(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID, starBuyPeriod, 64)
	if err != nil {
		return nil, err
	}
	ordinal := int64(0)
	for _, count := range counts {
		ordinal += count
	}
	result, err := s.Entitlements.ClaimPurchaseTx(ctx, scope, appevents.Entitlement{RowID: ordinal + 1, Period: starBuyPeriod, Choice: int(row.ID)},
		appi5.MaterialCost{Scalars: []appi5.ScalarMaterialCost{{ResourceKey: "crystal", Amount: row.Price}}},
		func(context.Context, appevents.RewardReadScope) ([]events.RewardLine, error) {
			return []events.RewardLine{{Kind: events.RewardKindItem, ItemID: row.ItemID, Amount: row.ItemNum}}, nil
		})
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"awards": awardsAny(result.Awards)})
}

type apparams struct {
	action     string
	schema     string
	parameters json.RawMessage
}

func (s *StarTreasure) run(ctx context.Context, actor identity.ActorContext, op operation.Context, params apparams, body appevents.MutationBody) (map[string]any, error) {
	raw, err := s.Mutations.Run(ctx, actor, op, appevents.MutationRequest{
		ActivityID: s.ActivityID, Action: params.action, Parameters: params.parameters,
		ResultSchema: params.schema, PolicyVersion: d.PolicyID,
	}, body)
	if err != nil {
		return nil, err
	}
	return decodeReply(raw)
}

func (s *StarTreasure) loadState(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrenceID int64) (starState, error) {
	var state starState
	claim, err := s.Claims.ClaimTx(ctx, q, int64(playerID), occurrenceID, starStateTier, starStatePeriod)
	if err != nil {
		return starState{}, err
	}
	if claim != nil && len(claim.AwardBody) != 0 {
		if err := payload.Decode("player_event_claims", claim.PayloadVersion, claim.AwardBody, &state); err != nil {
			return starState{}, err
		}
	}
	return normalizeStarState(state), nil
}

func (s *StarTreasure) saveState(ctx context.Context, scope appevents.MutationScope, state starState) error {
	body, version, err := payload.Encode(normalizeStarState(state))
	if err != nil {
		return err
	}
	return saveClaimBody(ctx, s.Claims, scope, starStateTier, starStatePeriod, 1, body, version)
}

func normalizeStarState(state starState) starState {
	if state.CurrentFloor < 1 || state.CurrentFloor > d.StarTreasureMaxFloor {
		state.CurrentFloor = 1
	}
	if state.MaxFloor < state.CurrentFloor {
		state.MaxFloor = state.CurrentFloor
	}
	if state.MaxFloor > d.StarTreasureMaxFloor {
		state.MaxFloor = d.StarTreasureMaxFloor
	}
	shadow := make([]int64, d.StarTreasureCells)
	copy(shadow, state.ShadowMap)
	state.ShadowMap = shadow
	award := make([]int64, len(starFloorSpecials(state.CurrentFloor)))
	copy(award, state.AwardStatus)
	state.AwardStatus = award
	return state
}

func starFloorSpecials(floor int64) []d.StarSpecial {
	row, found := d.StarFloorOf(floor)
	if !found {
		return nil
	}
	return row.Specials
}

func starDetails(state starState) map[string]any {
	return map[string]any{
		"shadow_map":    int64ListAny(state.ShadowMap),
		"max_floor":     state.MaxFloor,
		"current_floor": state.CurrentFloor,
		"award_status":  int64ListAny(state.AwardStatus),
	}
}

func starReply(state starState) map[string]any {
	return map[string]any{
		"shadow_map":    int64ListAny(state.ShadowMap),
		"max_floor":     state.MaxFloor,
		"current_floor": state.CurrentFloor,
		"award_status":  int64ListAny(state.AwardStatus),
	}
}

func int64ListAny(values []int64) []any {
	out := make([]any, len(values))
	for index, value := range values {
		out[index] = value
	}
	return out
}

func awardsAny(awards []map[string]any) []any {
	out := make([]any, 0, len(awards))
	for _, award := range awards {
		out = append(out, award)
	}
	return out
}

func awarded(granted []map[string]any) []map[string]any {
	if granted == nil {
		return []map[string]any{}
	}
	return granted
}

func saveClaimBody(ctx context.Context, claims Claims, scope appevents.MutationScope, tier int64, period string, choice int, body json.RawMessage, version int16) error {
	existing, err := claims.ClaimTx(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID, tier, period)
	if err != nil {
		return err
	}
	if existing == nil {
		_, _, err = claims.InsertClaimTx(ctx, scope.Tx, appevents.Claim{
			PlayerID: int64(scope.Actor.PlayerID), OccurrenceID: scope.Occurrence.ID, Tier: tier, Period: period,
			Choice: choice, ClaimedAt: scope.TimedOperation.DecisionAt().UTC(),
			GrantReceipt: fmt.Sprintf("events:e11e:%d:%d:%s:%d", scope.Occurrence.ID, int64(scope.Actor.PlayerID), period, tier),
			AwardBody:    body, PayloadVersion: version,
		})
		return err
	}
	existing.PayloadVersion = version
	return claims.UpdateClaimReplyTx(ctx, scope.Tx, *existing, body)
}

func drawValue(operationContext operation.Context, label string, ordinal uint64) uint64 {
	derived := operationContext.Derive(label, ordinal)
	return binary.BigEndian.Uint64(derived[:8])
}

func decodeReply(raw json.RawMessage) (map[string]any, error) {
	var reply map[string]any
	if err := json.Unmarshal(raw, &reply); err != nil {
		return nil, err
	}
	return reply, nil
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

// SettleMinigameTx settles nothing: every reward grants at the action.
func (s *StarTreasure) SettleMinigameTx(ctx context.Context, t tx.Tx, occurrence events.Occurrence, at time.Time) error {
	if s == nil || s.ActivityID != d.ActivityStarTreasureID || t == nil || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != s.ActivityID {
		return appevents.ErrUnavailable
	}
	return nil
}

// PurgeMinigameTx deletes nothing: the activity keeps no state table.
func (s *StarTreasure) PurgeMinigameTx(context.Context, tx.Tx, time.Time, int) (int64, error) {
	return 0, nil
}

// StarModule is 1070's EA-17 registration.
func StarModule(child *StarTreasure) appevents.Module {
	return appevents.Module{
		ActivityID: d.ActivityStarTreasureID, Archetype: events.ArchetypeMinigame,
		Details: child, Minigame: child, TransactionalClaims: child, Catalogue: child,
	}
}

var (
	_ appevents.ActivityDetailBuilder      = (*StarTreasure)(nil)
	_ appevents.ExactActivityDetailBuilder = (*StarTreasure)(nil)
	_ appevents.MinigameChild              = (*StarTreasure)(nil)
	_ appevents.CatalogueReadiness         = (*StarTreasure)(nil)
	_ appevents.TransactionalClaims        = (*StarTreasure)(nil)
)
