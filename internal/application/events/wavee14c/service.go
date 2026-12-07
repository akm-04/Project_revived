// Package wavee14c applies Wave E14C activity 1203 (Dusk of the Gods /
// Ragnarok, MIDs 2928-2959) on the shared event foundation. The per-player
// state, the co-op rooms and the two rank boards are rows of the shared claim
// ledger, so the wave adds no migration.
package wavee14c

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/application/playerdirectory"
	"gxb.local/backend/v2/internal/domain/character"
	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee14c"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// Claims is the shared claim-ledger surface the child needs.
type Claims interface {
	ClaimTx(context.Context, tx.Queryer, int64, int64, int64, string) (*appevents.Claim, error)
	InsertClaimTx(context.Context, tx.Tx, appevents.Claim) (appevents.Claim, bool, error)
	UpdateClaimReplyTx(context.Context, tx.Tx, appevents.Claim, json.RawMessage) error
}

// RoomRecord is one stored co-op room row.
type RoomRecord struct {
	OwnerID int64
	RoomID  int64
	Body    json.RawMessage
}

// Board reads the occurrence-scoped room and rank rows the claim ledger holds.
type Board interface {
	WaveE14CRoomsTx(context.Context, tx.Queryer, int64, string, int) ([]RoomRecord, error)
	WaveE14CRoomTx(context.Context, tx.Queryer, int64, string, int64) (*RoomRecord, error)
	WaveE14CPlayerRoomTx(context.Context, tx.Queryer, int64, string, int64) (*RoomRecord, error)
	WaveE14CNextRoomIDTx(context.Context, tx.Queryer, int64, string) (int64, error)
	WaveE14CRankTx(context.Context, tx.Queryer, int64, string, int) ([]appevents.RankEntry, error)
	WaveE14CPlayerRankTx(context.Context, tx.Queryer, int64, string, identity.PlayerID) (int64, error)
}

// Occurrences reads the running occurrence of activity 1203.
type Occurrences interface {
	ActiveOccurrenceTx(context.Context, tx.Queryer, int64, int64, time.Time) (*events.Occurrence, error)
}

// Profiles reads the canonical player directory cards of the room and rank rows.
type Profiles interface {
	ProfilesTx(context.Context, tx.Queryer, []identity.PlayerID) (map[identity.PlayerID]playerdirectory.Profile, error)
}

// Stacks reads one material balance for the gacha ticket fallback.
type Stacks interface {
	ReadStackTx(context.Context, tx.Queryer, identity.PlayerID, int64) (economy.StackState, bool, error)
}

// Costs debits the shop, gacha and boss prices through i5.
type Costs interface {
	DebitMaterialCostTx(context.Context, tx.Tx, identity.PlayerID, appi5.MaterialCost, operation.Context) (appi5.MaterialDebitResult, error)
}

// Clock reads PostgreSQL authoritative time for the read-only routes.
type Clock interface {
	Now(context.Context) (time.Time, error)
}

// Catalogue proves the pinned content revision carries every reward line.
type Catalogue interface {
	CheckRewardsTxAtRevision(context.Context, tx.Queryer, string, []events.RewardLine) error
}

// MissionFacts reads occurrence-window objective facts for missions 2, 4, and 5.
type MissionFacts interface {
	SumFactDeltaTx(context.Context, tx.Queryer, identity.PlayerID, string, time.Time, time.Time) (int64, error)
	SumFactDeltaByDomainsTx(context.Context, tx.Queryer, identity.PlayerID, string, []string, time.Time, time.Time) (int64, error)
}

// MissionSpends reads occurrence-window spends for missions 3 and 6.
type MissionSpends interface {
	SpendWindowTx(context.Context, tx.Queryer, identity.PlayerID, string, time.Time, time.Time) (int64, error)
}

// MissionGains reads occurrence-window gains for missions 7 and 8.
type MissionGains interface {
	GainWindowTx(context.Context, tx.Queryer, identity.PlayerID, string, time.Time, time.Time) (int64, error)
	GainResourcesWindowTx(context.Context, tx.Queryer, identity.PlayerID, []string, time.Time, time.Time) (int64, error)
}

// ScrollContent resolves hero scroll item IDs for mission 7.
type ScrollContent interface {
	ActiveRevision(context.Context, tx.Queryer) (string, error)
	HeroPieceMappingsTx(context.Context, tx.Queryer, string) ([]character.HeroPieceMapping, error)
}

// Child is activity 1203's application surface. Mutations is a pointer so the
// composition root attaches the shared runner after the module list exists.
type Child struct {
	Claims       Claims
	Board        Board
	Occurrences  Occurrences
	Profiles     Profiles
	Stacks       Stacks
	Costs        Costs
	Catalogue    Catalogue
	Facts        MissionFacts
	Spends       MissionSpends
	Gains        MissionGains
	Content      ScrollContent
	RoomNotices  RoomNoticeEmitter
	Entitlements appevents.Entitlements
	Clock        Clock
	Reads        tx.Runner
	Mutations    *appevents.MutationRunner
}

// Request shapes of the stock MIDs.

type StartFightRequest struct {
	CampaignID int64
	Formation  []int64
	PetID      int64
}

type FightResultRequest struct {
	CampaignID int64
	Star       int64
	PartnerIDs []int64
	PetID      int64
}

type ExchangeRequest struct {
	ID  int64
	Num int64
}

type GetAwardRequest struct {
	Index int64
	Num   int64
}

type RoomRequest struct {
	RoomID   int64
	IsPublic int64
}

type PosRequest struct {
	Formation  []int64
	Position   int64
	Damage     int64
	HeroStatus string
}

type FriendRequest struct {
	PlayerID int64
}

func (c *Child) ready() bool {
	return c != nil && c.Claims != nil && c.Board != nil && c.Occurrences != nil && c.Profiles != nil &&
		c.Stacks != nil && c.Costs != nil && c.Catalogue != nil && c.Entitlements.Claims != nil &&
		c.Entitlements.Grant.Grants != nil && c.Mutations != nil && c.Reads.DB != nil
}

func (c *Child) readReady() bool {
	return c != nil && c.Claims != nil && c.Board != nil && c.Occurrences != nil && c.Profiles != nil &&
		c.Clock != nil && c.Reads.DB != nil
}

// CheckCatalogueTx proves the pinned revision resolves every item the wave can
// grant: the six campaign first clears, the gacha and both shop tables, every
// gift row and the two currencies.
func (c *Child) CheckCatalogueTx(ctx context.Context, q tx.Queryer, activityID int64, revision string) error {
	if c == nil || q == nil || revision == "" || c.Catalogue == nil || activityID != d.ActivityID {
		return appevents.ErrCatalogueMissing
	}
	lines := []events.RewardLine{
		{Kind: events.RewardKindCurrency, ResourceKey: "crystal", Amount: 1},
		{Kind: events.RewardKindCurrency, ResourceKey: "mana", Amount: 1},
	}
	for _, campaign := range d.Campaigns {
		lines = append(lines, events.RewardLine{Kind: events.RewardKindItem, ItemID: campaign.FirstItemID, Amount: 1})
	}
	for _, row := range d.GachaRows {
		lines = append(lines, events.RewardLine{Kind: events.RewardKindItem, ItemID: row.ItemID, Amount: 1})
	}
	for _, row := range d.ShopRows {
		lines = append(lines, shopRewardLine(row))
	}
	for _, row := range d.GachaShopRows {
		lines = append(lines, events.RewardLine{Kind: events.RewardKindItem, ItemID: row.ItemID, Amount: 1})
	}
	for giftID := int64(91203101); giftID <= d.MissionGiftID; giftID++ {
		gift, found := d.GiftFor(giftID)
		if !found {
			continue
		}
		for _, itemID := range gift.ItemIDs {
			lines = append(lines, events.RewardLine{Kind: events.RewardKindItem, ItemID: itemID, Amount: 1})
		}
	}
	if err := c.Catalogue.CheckRewardsTxAtRevision(ctx, q, revision, lines); err != nil {
		if errors.Is(err, economy.ErrUnknownResource) {
			return appevents.ErrCatalogueMissing
		}
		return err
	}
	return nil
}

func shopRewardLine(row d.ShopRow) events.RewardLine {
	return events.RewardLine{Kind: events.RewardKindItem, ItemID: row.GrantItemID(), Amount: 1}
}

// DetailsTx builds the MID 229 details object: the client reads its own MID
// 2928 model, so the object only carries the activity identity.
func (c *Child) DetailsTx(_ context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	if q == nil || !playerID.Valid() || occurrence.ID <= 0 || occurrence.ActivityID != d.ActivityID || at.IsZero() {
		return nil, appevents.ErrUnavailable
	}
	return map[string]any{"activity_id": d.ActivityID}, nil
}

// SettleMinigameTx settles nothing: every reward grants at the fight, shop,
// gacha or mission action.
func (c *Child) SettleMinigameTx(_ context.Context, t tx.Tx, occurrence events.Occurrence, at time.Time) error {
	if c == nil || t == nil || occurrence.ID <= 0 || at.IsZero() {
		return appevents.ErrUnavailable
	}
	return nil
}

// PurgeMinigameTx deletes nothing: the state lives in the kept claim ledger.
func (c *Child) PurgeMinigameTx(context.Context, tx.Tx, time.Time, int) (int64, error) {
	return 0, nil
}

// Module registers activity 1203 as a MINIGAME child of the shared runtime.
func Module(child *Child) appevents.Module {
	return appevents.Module{ActivityID: d.ActivityID, Archetype: events.ArchetypeMinigame, Details: child, Minigame: child, Catalogue: child}
}

// Info serves MID 2928: the campaign map with its first-enter flag.
func (c *Child) Info(ctx context.Context, actor identity.ActorContext, op operation.Context) (map[string]any, error) {
	if !c.readReady() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	at, err := c.Clock.Now(ctx)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	_, err = c.Reads.Run(ctx, op, appi5.DefaultProfile(), tx.Options{Isolation: tx.RepeatableRead, ReadOnly: true}, tx.RetryPolicy{MaxAttempts: 1}, nil,
		func(ctx context.Context, scope tx.Scope) error {
			occurrence, err := c.openOccurrence(ctx, scope.Tx, actor.LogicalServerID, at)
			if err != nil {
				return err
			}
			body, err := c.campaignBody(ctx, scope.Tx, actor.PlayerID, occurrence.ID)
			if err != nil {
				return err
			}
			out = map[string]any{"campaign_info": body}
			return nil
		})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// CampInfo serves MID 2929: the same campaign object at the top level.
func (c *Child) CampInfo(ctx context.Context, actor identity.ActorContext, op operation.Context) (map[string]any, error) {
	if !c.readReady() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	at, err := c.Clock.Now(ctx)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	_, err = c.Reads.Run(ctx, op, appi5.DefaultProfile(), tx.Options{Isolation: tx.RepeatableRead, ReadOnly: true}, tx.RetryPolicy{MaxAttempts: 1}, nil,
		func(ctx context.Context, scope tx.Scope) error {
			occurrence, err := c.openOccurrence(ctx, scope.Tx, actor.LogicalServerID, at)
			if err != nil {
				return err
			}
			body, err := c.campaignBody(ctx, scope.Tx, actor.PlayerID, occurrence.ID)
			if err != nil {
				return err
			}
			out = body
			return nil
		})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// MissionInfo serves MID 2933: the parallel mission arrays the task window
// indexes left to right.
func (c *Child) MissionInfo(ctx context.Context, actor identity.ActorContext, op operation.Context) (map[string]any, error) {
	if !c.readReady() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	at, err := c.Clock.Now(ctx)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	_, err = c.Reads.Run(ctx, op, appi5.DefaultProfile(), tx.Options{Isolation: tx.RepeatableRead, ReadOnly: true}, tx.RetryPolicy{MaxAttempts: 1}, nil,
		func(ctx context.Context, scope tx.Scope) error {
			occurrence, err := c.openOccurrence(ctx, scope.Tx, actor.LogicalServerID, at)
			if err != nil {
				return err
			}
			state, _, err := c.loadState(ctx, scope.Tx, actor.PlayerID, occurrence.ID)
			if err != nil {
				return err
			}
			if err := c.hydrateMissions(ctx, scope.Tx, actor.PlayerID, *occurrence, at, &state); err != nil {
				return err
			}
			out = missionBody(state)
			return nil
		})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// RoomList serves MID 2937: up to three public rooms of the occurrence.
func (c *Child) RoomList(ctx context.Context, actor identity.ActorContext, op operation.Context) (map[string]any, error) {
	if !c.readReady() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	at, err := c.Clock.Now(ctx)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	_, err = c.Reads.Run(ctx, op, appi5.DefaultProfile(), tx.Options{Isolation: tx.RepeatableRead, ReadOnly: true}, tx.RetryPolicy{MaxAttempts: 1}, nil,
		func(ctx context.Context, scope tx.Scope) error {
			occurrence, err := c.openOccurrence(ctx, scope.Tx, actor.LogicalServerID, at)
			if err != nil {
				return err
			}
			rooms, err := c.Board.WaveE14CRoomsTx(ctx, scope.Tx, occurrence.ID, d.RoomPeriod, d.RoomScanLimit)
			if err != nil {
				return err
			}
			rows := make([]d.Room, 0, len(rooms))
			for _, record := range rooms {
				var room d.Room
				if err := json.Unmarshal(record.Body, &room); err != nil {
					continue
				}
				if room.RoomID <= 0 || room.Finished || !room.IsPublic {
					continue
				}
				rows = append(rows, room.Normalize())
				if len(rows) >= d.RoomListLimit {
					break
				}
			}
			out = map[string]any{"rooms": c.roomBodies(ctx, scope.Tx, rows)}
			return nil
		})
	if err != nil {
		return nil, err
	}
	rows, _ := out["rooms"].([]any)
	return map[string]any{"room_list": rows}, nil
}

// ShopInfo serves MID 2939: the gacha-shop purchase counters.
func (c *Child) ShopInfo(ctx context.Context, actor identity.ActorContext, op operation.Context) (map[string]any, error) {
	if !c.readReady() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	at, err := c.Clock.Now(ctx)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	_, err = c.Reads.Run(ctx, op, appi5.DefaultProfile(), tx.Options{Isolation: tx.RepeatableRead, ReadOnly: true}, tx.RetryPolicy{MaxAttempts: 1}, nil,
		func(ctx context.Context, scope tx.Scope) error {
			occurrence, err := c.openOccurrence(ctx, scope.Tx, actor.LogicalServerID, at)
			if err != nil {
				return err
			}
			state, _, err := c.loadState(ctx, scope.Tx, actor.PlayerID, occurrence.ID)
			if err != nil {
				return err
			}
			out = map[string]any{"exchange_times": append([]int64(nil), state.GachaShopTimes...)}
			return nil
		})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// BossInfo serves MID 2944: the boss shop's purchase counters, the object the
// stock ragnarok_shop window receives.
func (c *Child) BossInfo(ctx context.Context, actor identity.ActorContext, op operation.Context) (map[string]any, error) {
	if !c.readReady() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	at, err := c.Clock.Now(ctx)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	_, err = c.Reads.Run(ctx, op, appi5.DefaultProfile(), tx.Options{Isolation: tx.RepeatableRead, ReadOnly: true}, tx.RetryPolicy{MaxAttempts: 1}, nil,
		func(ctx context.Context, scope tx.Scope) error {
			occurrence, err := c.openOccurrence(ctx, scope.Tx, actor.LogicalServerID, at)
			if err != nil {
				return err
			}
			state, _, err := c.loadState(ctx, scope.Tx, actor.PlayerID, occurrence.ID)
			if err != nil {
				return err
			}
			out = map[string]any{"exchange_times": append([]int64(nil), state.ShopTimes...)}
			return nil
		})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// RankList serves MID 2945: the carry and score boards plus the viewer row.
func (c *Child) RankList(ctx context.Context, actor identity.ActorContext, op operation.Context) (map[string]any, error) {
	if !c.readReady() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	at, err := c.Clock.Now(ctx)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	_, err = c.Reads.Run(ctx, op, appi5.DefaultProfile(), tx.Options{Isolation: tx.RepeatableRead, ReadOnly: true}, tx.RetryPolicy{MaxAttempts: 1}, nil,
		func(ctx context.Context, scope tx.Scope) error {
			occurrence, err := c.openOccurrence(ctx, scope.Tx, actor.LogicalServerID, at)
			if err != nil {
				return err
			}
			out, err = c.rankBody(ctx, scope.Tx, occurrence.ID, actor)
			return err
		})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (c *Child) rankBody(ctx context.Context, q tx.Queryer, occurrenceID int64, actor identity.ActorContext) (map[string]any, error) {
	scoreRows, err := c.Board.WaveE14CRankTx(ctx, q, occurrenceID, d.ScorePeriod, d.RankLimit)
	if err != nil {
		return nil, err
	}
	carryRows, err := c.Board.WaveE14CRankTx(ctx, q, occurrenceID, d.CarryPeriod, d.RankLimit)
	if err != nil {
		return nil, err
	}
	players := make([]identity.PlayerID, 0, len(scoreRows)+len(carryRows))
	seen := map[identity.PlayerID]bool{}
	for _, rows := range [][]appevents.RankEntry{scoreRows, carryRows} {
		for _, entry := range rows {
			if !seen[entry.PlayerID] {
				seen[entry.PlayerID] = true
				players = append(players, entry.PlayerID)
			}
		}
	}
	profiles, err := c.Profiles.ProfilesTx(ctx, q, players)
	if err != nil {
		return nil, err
	}
	scoreSelfRank, err := c.Board.WaveE14CPlayerRankTx(ctx, q, occurrenceID, d.ScorePeriod, actor.PlayerID)
	if err != nil {
		return nil, err
	}
	carrySelfRank, err := c.Board.WaveE14CPlayerRankTx(ctx, q, occurrenceID, d.CarryPeriod, actor.PlayerID)
	if err != nil {
		return nil, err
	}
	server := int64(actor.LogicalServerID)
	return map[string]any{
		"score_rank":      rankEntries(scoreRows, profiles, server),
		"carry_rank":      rankEntries(carryRows, profiles, server),
		"self_score":      scoreOf(scoreRows, actor.PlayerID),
		"self_score_rank": scoreSelfRank,
		"self_carry":      scoreOf(carryRows, actor.PlayerID),
		"self_carry_rank": carrySelfRank,
	}, nil
}

func rankEntries(rows []appevents.RankEntry, profiles map[identity.PlayerID]playerdirectory.Profile, server int64) []any {
	entries := make([]any, 0, len(rows))
	for _, entry := range rows {
		profile := profiles[entry.PlayerID]
		entries = append(entries, map[string]any{
			"score": entry.Score,
			"player_info": map[string]any{
				"player_id":       int64(entry.PlayerID),
				"player_name":     profile.Name,
				"region":          server,
				"lev":             profile.Level,
				"conquer_lev":     profile.ConquerLevel,
				"conquer_loop_id": profile.ConquerLoopID,
				"avatar_id":       profile.AvatarID,
				"avatar_frame_id": profile.AvatarFrameID,
			},
		})
	}
	return entries
}

func scoreOf(rows []appevents.RankEntry, playerID identity.PlayerID) int64 {
	for _, entry := range rows {
		if entry.PlayerID == playerID {
			return entry.Score
		}
	}
	return 0
}

func (c *Child) campaignBody(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrenceID int64) (map[string]any, error) {
	state, _, err := c.loadState(ctx, q, playerID, occurrenceID)
	if err != nil {
		return nil, err
	}
	campaignList := make(map[string]any, len(d.Campaigns))
	for _, campaign := range d.Campaigns {
		key := strconv.FormatInt(campaign.CampaignID, 10)
		campaignList[key] = map[string]any{"star": state.CampaignStars[key]}
	}
	firstEnter := int64(1)
	if state.FirstEnter {
		firstEnter = 0
	}
	return map[string]any{
		"base_info":     map[string]any{"first_enter": firstEnter},
		"campaign_list": campaignList,
	}, nil
}

func missionBody(state d.State) map[string]any {
	ids := make([]int64, 0, len(d.Missions))
	counts := make([]int64, 0, len(d.Missions))
	levels := make([]int64, 0, len(d.Missions))
	for _, mission := range d.Missions {
		key := strconv.FormatInt(mission.ID, 10)
		ids = append(ids, mission.ID)
		counts = append(counts, state.MissionCounts[key])
		levels = append(levels, state.MissionLevels[key])
	}
	award := int64(0)
	if state.MissionClaimed {
		award = 1
	}
	return map[string]any{
		"mission_ids":    ids,
		"mission_counts": counts,
		"mission_levs":   levels,
		"is_award":       award,
	}
}

func (c *Child) roomBodies(ctx context.Context, q tx.Queryer, rooms []d.Room) []any {
	if len(rooms) == 0 {
		return []any{}
	}
	players := make([]identity.PlayerID, 0, len(rooms)*d.RoomMemberLimit)
	seen := map[identity.PlayerID]bool{}
	for _, room := range rooms {
		for _, member := range room.Members {
			id := identity.PlayerID(member)
			if !seen[id] {
				seen[id] = true
				players = append(players, id)
			}
		}
	}
	profiles, err := c.Profiles.ProfilesTx(ctx, q, players)
	if err != nil {
		profiles = map[identity.PlayerID]playerdirectory.Profile{}
	}
	out := make([]any, 0, len(rooms))
	for _, room := range rooms {
		out = append(out, roomBody(room, profiles))
	}
	return out
}

func roomBody(room d.Room, profiles map[identity.PlayerID]playerdirectory.Profile) map[string]any {
	infos := make([]any, 0, len(room.Members))
	for _, member := range room.Members {
		profile := profiles[identity.PlayerID(member)]
		infos = append(infos, map[string]any{
			"player_id":       member,
			"player_name":     profile.Name,
			"lev":             profile.Level,
			"conquer_lev":     profile.ConquerLevel,
			"conquer_loop_id": profile.ConquerLoopID,
			"avatar_id":       profile.AvatarID,
			"avatar_frame_id": profile.AvatarFrameID,
		})
	}
	public := int64(0)
	if room.IsPublic {
		public = 1
	}
	return map[string]any{
		"room_id":      room.RoomID,
		"owner":        room.Owner,
		"is_public":    public,
		"members":      room.Members,
		"member_infos": infos,
	}
}

func (c *Child) openOccurrence(ctx context.Context, q tx.Queryer, server identity.LogicalServerID, at time.Time) (*events.Occurrence, error) {
	occurrence, err := c.Occurrences.ActiveOccurrenceTx(ctx, q, int64(server), d.ActivityID, at)
	if err != nil {
		return nil, err
	}
	if occurrence == nil || !occurrence.Active(at) {
		return nil, refused("the activity is not running")
	}
	return occurrence, nil
}

func (c *Child) loadState(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrenceID int64) (d.State, *appevents.Claim, error) {
	claim, err := c.Claims.ClaimTx(ctx, q, int64(playerID), occurrenceID, 1, d.StatePeriod)
	if err != nil {
		return d.State{}, nil, err
	}
	if claim == nil || len(claim.AwardBody) == 0 {
		return d.NewState(), nil, nil
	}
	var state d.State
	if err := json.Unmarshal(claim.AwardBody, &state); err != nil {
		return d.State{}, nil, err
	}
	return state.Normalize(), claim, nil
}

func (c *Child) saveState(ctx context.Context, scope appevents.MutationScope, state d.State, stored *appevents.Claim) error {
	body, err := json.Marshal(state.Normalize())
	if err != nil {
		return err
	}
	if stored != nil {
		stored.PayloadVersion = 1
		return c.Claims.UpdateClaimReplyTx(ctx, scope.Tx, *stored, body)
	}
	_, _, err = c.Claims.InsertClaimTx(ctx, scope.Tx, appevents.Claim{
		PlayerID: int64(scope.Actor.PlayerID), OccurrenceID: scope.Occurrence.ID, Tier: 1,
		Period: d.StatePeriod, Choice: 1, ClaimedAt: scope.TimedOperation.DecisionAt().UTC(),
		GrantReceipt: fmt.Sprintf("events:e14c:%d:%d:state", scope.Occurrence.ID, int64(scope.Actor.PlayerID)),
		AwardBody:    body, PayloadVersion: 1,
	})
	return err
}

func (c *Child) run(ctx context.Context, actor identity.ActorContext, op operation.Context, action, schema string, parameters any, body appevents.MutationBody) (map[string]any, error) {
	raw, err := json.Marshal(parameters)
	if err != nil {
		return nil, err
	}
	reply, err := c.Mutations.Run(ctx, actor, op, appevents.MutationRequest{
		ActivityID: d.ActivityID, Action: action, Parameters: raw, ResultSchema: schema, PolicyVersion: d.PolicyID,
	}, body)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	if err := json.Unmarshal(reply, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func requireRunning(scope appevents.MutationScope) error {
	if scope.Occurrence.State(scope.TimedOperation.DecisionAt()) != events.PhaseRunning {
		return refused("the activity is not running")
	}
	return nil
}

func grantLines(gift d.Gift) []events.RewardLine {
	lines := make([]events.RewardLine, 0, len(gift.ItemIDs))
	for index, itemID := range gift.ItemIDs {
		if index >= len(gift.Nums) {
			break
		}
		lines = append(lines, events.RewardLine{Kind: events.RewardKindItem, ItemID: itemID, Amount: gift.Nums[index]})
	}
	return lines
}

func (c *Child) grantGift(ctx context.Context, scope appevents.MutationScope, giftID int64, businessKey string) ([]map[string]any, error) {
	gift, found := d.GiftFor(giftID)
	if !found {
		return []map[string]any{}, nil
	}
	lines := grantLines(gift)
	if len(lines) == 0 {
		return []map[string]any{}, nil
	}
	return c.Entitlements.Grant.GrantLines(ctx, scope.Tx, scope.Actor, scope.GrantOperation, &scope.Occurrence, lines, scope.ContentRevision, businessKey)
}

func flag(value bool) int64 {
	if value {
		return 1
	}
	return 0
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
	_ appevents.ActivityDetailBuilder = (*Child)(nil)
	_ appevents.MinigameChild         = (*Child)(nil)
	_ appevents.CatalogueReadiness    = (*Child)(nil)
)
