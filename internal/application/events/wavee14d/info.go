package wavee14d

import (
	"context"
	"encoding/json"
	"sort"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/application/playerdirectory"
	d "gxb.local/backend/v2/internal/domain/events/wavee14d"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/modes"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// partyLogEntry is one row of the 3073 gift log. Base is the server base point
// credited to the recipient; it is stored but not echoed by 3073.
type partyLogEntry struct {
	FromPlayer   int64   `json:"from_player"`
	Items        []int64 `json:"items"`
	Nums         []int64 `json:"nums"`
	SendPoint    int64   `json:"send_point"`
	ReceivePoint int64   `json:"receive_point"`
	Base         int64   `json:"base"`
	Time         int64   `json:"time"`
}

// partyReceived derives the recipient's totals from the append-only gift log,
// so two senders racing never overwrite each other's points.
func (c *Child) partyReceived(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrenceID int64, at time.Time) (total, today int64, err error) {
	claims, err := c.ListClaims(ctx, q, playerID, occurrenceID, d.PartyLogPeriod)
	if err != nil {
		return 0, 0, err
	}
	dayStart := modes.DayBegins(dayOf(at)).Unix()
	for _, claim := range claims {
		var entry partyLogEntry
		if err := json.Unmarshal(claim.AwardBody, &entry); err != nil {
			return 0, 0, err
		}
		total += entry.Base
		if entry.Time >= dayStart {
			today += entry.Base
		}
	}
	return total, today, nil
}

func flag(value bool) int64 {
	if value {
		return 1
	}
	return 0
}

func (c *Child) loadMonopoly(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrenceID int64) (d.MonopolyState, *appevents.Claim, error) {
	var state d.MonopolyState
	claim, found, err := c.loadBody(ctx, q, playerID, occurrenceID, 1, d.StatePeriod, &state)
	if err != nil {
		return d.MonopolyState{}, nil, err
	}
	if !found {
		return d.NewMonopolyState(), nil, nil
	}
	return state.Normalize(), claim, nil
}

func (c *Child) loadGacha(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrenceID int64) (d.GachaState, *appevents.Claim, error) {
	var state d.GachaState
	claim, found, err := c.loadBody(ctx, q, playerID, occurrenceID, 1, d.GachaPeriod, &state)
	if err != nil {
		return d.GachaState{}, nil, err
	}
	if !found {
		return d.NewGachaState(), nil, nil
	}
	return state.Normalize(), claim, nil
}

func (c *Child) loadBoss(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrenceID, day int64) (d.BossState, *appevents.Claim, error) {
	var state d.BossState
	claim, found, err := c.loadBody(ctx, q, playerID, occurrenceID, 1, d.BossPeriod, &state)
	if err != nil {
		return d.BossState{}, nil, err
	}
	if !found {
		return d.NewBossState(day), nil, nil
	}
	return state.Normalize(), claim, nil
}

func (c *Child) loadParty(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrenceID int64) (d.PartyState, *appevents.Claim, error) {
	var state d.PartyState
	claim, found, err := c.loadBody(ctx, q, playerID, occurrenceID, 1, d.PartyPeriod, &state)
	if err != nil {
		return d.PartyState{}, nil, err
	}
	if !found {
		return d.NewPartyState(), nil, nil
	}
	return state.Normalize(), claim, nil
}

func (c *Child) claimedFlags(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrenceID int64, period string) (map[int64]bool, error) {
	out := make(map[int64]bool, 8)
	for id := int64(1); id <= 8; id++ {
		claim, err := c.Claims.ClaimTx(ctx, q, int64(playerID), occurrenceID, id, period)
		if err != nil {
			return nil, err
		}
		out[id] = claim != nil
	}
	return out, nil
}

func (c *Child) serverDamage(ctx context.Context, q tx.Queryer, occurrenceID int64) (int64, error) {
	return c.Board.WaveE13AHurtTotalTx(ctx, q, occurrenceID, d.BossHurtPeriod)
}

func (c *Child) bossObject(state d.BossState, serverDamage int64, awards map[int64]bool) map[string]any {
	return map[string]any{
		"diffculty":      state.Difficulty,
		"stage":          d.BossStage(serverDamage),
		"boss_hp":        d.BossRemaining(serverDamage),
		"boss_kill":      state.BossKill,
		"buy_time":       state.BuyTime,
		"challenge_time": state.ChallengeTime,
		"point":          state.Point,
		"is_award":       isAwardFlags(awards),
		"is_fighting":    flag(state.Fighting),
	}
}

func poolString(ids []int64) string {
	out := ""
	for index, id := range ids {
		if index > 0 {
			out += "|"
		}
		out += itoa(id)
	}
	return out
}

func itoa(value int64) string {
	if value == 0 {
		return "0"
	}
	negative := value < 0
	if negative {
		value = -value
	}
	var digits [20]byte
	index := len(digits)
	for value > 0 {
		index--
		digits[index] = byte('0' + value%10)
		value /= 10
	}
	if negative {
		index--
		digits[index] = '-'
	}
	return string(digits[index:])
}

// Info serves MID 3040 FIFTH_ANNI_GET_INFO: the whole dashboard in one
// side-effect-free read.
func (c *Child) Info(ctx context.Context, actor identity.ActorContext, op operation.Context) (map[string]any, error) {
	if !c.readReady() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	at, err := c.Clock.Now(ctx)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	err = c.readRun(ctx, op, func(ctx context.Context, scope tx.Scope) error {
		occurrence, err := c.openOccurrence(ctx, scope.Tx, actor.LogicalServerID, at)
		if err != nil {
			return err
		}
		day := dayOf(at)
		monopoly, _, err := c.loadMonopoly(ctx, scope.Tx, actor.PlayerID, occurrence.ID)
		if err != nil {
			return err
		}
		gacha, _, err := c.loadGacha(ctx, scope.Tx, actor.PlayerID, occurrence.ID)
		if err != nil {
			return err
		}
		party, _, err := c.loadParty(ctx, scope.Tx, actor.PlayerID, occurrence.ID)
		if err != nil {
			return err
		}
		received, _, err := c.partyReceived(ctx, scope.Tx, actor.PlayerID, occurrence.ID, at)
		if err != nil {
			return err
		}
		partyAwards, err := c.claimedFlags(ctx, scope.Tx, actor.PlayerID, occurrence.ID, d.PartyAwardPeriod)
		if err != nil {
			return err
		}
		boss, _, err := c.loadBoss(ctx, scope.Tx, actor.PlayerID, occurrence.ID, day)
		if err != nil {
			return err
		}
		boss.DailyReset(day)
		bossAwards, err := c.claimedFlags(ctx, scope.Tx, actor.PlayerID, occurrence.ID, d.BossAwardPeriod)
		if err != nil {
			return err
		}
		damage, err := c.serverDamage(ctx, scope.Tx, occurrence.ID)
		if err != nil {
			return err
		}
		monopoly = monopoly.DailyGrant(day)
		gacha = gacha.Normalize()
		out = map[string]any{
			"mono_info": map[string]any{
				"pos":       monopoly.Position,
				"move_time": monopoly.MoveTimes,
				"round":     monopoly.Round,
			},
			"gacha_info": map[string]any{
				"is_locked": flag(gacha.Locked),
				"pool_1":    poolString(gacha.Pools[0]),
				"pool_2":    poolString(gacha.Pools[1]),
				"pool_3":    poolString(gacha.Pools[2]),
			},
			"party_info": map[string]any{
				"send_point":    party.SendPoint,
				"receive_point": received,
				"is_award":      isAwardFlags(partyAwards),
			},
			"boss_info": c.bossObject(boss, damage, bossAwards),
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// BossInfo serves MID 3052 FIFTH_ANNI_BOSS_GET_INFO.
func (c *Child) BossInfo(ctx context.Context, actor identity.ActorContext, op operation.Context) (map[string]any, error) {
	if !c.readReady() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	at, err := c.Clock.Now(ctx)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	err = c.readRun(ctx, op, func(ctx context.Context, scope tx.Scope) error {
		occurrence, err := c.openOccurrence(ctx, scope.Tx, actor.LogicalServerID, at)
		if err != nil {
			return err
		}
		day := dayOf(at)
		state, _, err := c.loadBoss(ctx, scope.Tx, actor.PlayerID, occurrence.ID, day)
		if err != nil {
			return err
		}
		state.DailyReset(day)
		awards, err := c.claimedFlags(ctx, scope.Tx, actor.PlayerID, occurrence.ID, d.BossAwardPeriod)
		if err != nil {
			return err
		}
		damage, err := c.serverDamage(ctx, scope.Tx, occurrence.ID)
		if err != nil {
			return err
		}
		out = c.bossObject(state, damage, awards)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// BossRank serves MID 3051 FIFTH_ANNI_BOSS_GET_RANK.
func (c *Child) BossRank(ctx context.Context, actor identity.ActorContext, op operation.Context) (map[string]any, error) {
	return c.rankReply(ctx, actor, op, d.BossRankPeriod)
}

func (c *Child) rankReply(ctx context.Context, actor identity.ActorContext, op operation.Context, period string) (map[string]any, error) {
	if !c.readReady() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	at, err := c.Clock.Now(ctx)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	err = c.readRun(ctx, op, func(ctx context.Context, scope tx.Scope) error {
		occurrence, err := c.openOccurrence(ctx, scope.Tx, actor.LogicalServerID, at)
		if err != nil {
			return err
		}
		entries, err := c.Board.WaveE13AHurtRankTx(ctx, scope.Tx, occurrence.ID, period, d.RankDisplayLimit)
		if err != nil {
			return err
		}
		self, err := c.Board.WaveE13APlayerRankTx(ctx, scope.Tx, occurrence.ID, period, actor.PlayerID)
		if err != nil {
			return err
		}
		out, err = c.rankObject(ctx, scope.Tx, entries, self)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (c *Child) rankObject(ctx context.Context, q tx.Queryer, entries []appevents.RankEntry, selfRank int64) (map[string]any, error) {
	ids := make([]identity.PlayerID, 0, len(entries))
	for _, entry := range entries {
		ids = append(ids, entry.PlayerID)
	}
	profiles, err := c.Directory.ProfilesTx(ctx, q, ids)
	if err != nil {
		return nil, err
	}
	rows := make([]any, 0, len(entries))
	for _, entry := range entries {
		rows = append(rows, map[string]any{
			"player_info": playerInfo(profiles[entry.PlayerID]),
			"point":       entry.Score,
		})
	}
	return map[string]any{"self_rank": selfRank, "rank_list": rows}, nil
}

func playerInfo(profile playerdirectory.Profile) map[string]any {
	return map[string]any{
		"player_id":       int64(profile.PlayerID),
		"player_name":     profile.Name,
		"avatar_id":       profile.AvatarID,
		"avatar_frame_id": profile.AvatarFrameID,
		"lev":             profile.Level,
		"conquer_lev":     profile.ConquerLevel,
		"conquer_loop_id": profile.ConquerLoopID,
	}
}

// PartyLogs serves MID 3073: a bare array, newest first.
func (c *Child) PartyLogs(ctx context.Context, actor identity.ActorContext, op operation.Context) (any, error) {
	if !c.readReady() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	at, err := c.Clock.Now(ctx)
	if err != nil {
		return nil, err
	}
	var out []any
	err = c.readRun(ctx, op, func(ctx context.Context, scope tx.Scope) error {
		occurrence, err := c.openOccurrence(ctx, scope.Tx, actor.LogicalServerID, at)
		if err != nil {
			return err
		}
		claims, err := c.ListClaims(ctx, scope.Tx, actor.PlayerID, occurrence.ID, d.PartyLogPeriod)
		if err != nil {
			return err
		}
		entries := make([]partyLogEntry, 0, len(claims))
		froms := make([]identity.PlayerID, 0, len(claims))
		for _, claim := range claims {
			var entry partyLogEntry
			if err := json.Unmarshal(claim.AwardBody, &entry); err != nil {
				return err
			}
			entries = append(entries, entry)
			froms = append(froms, identity.PlayerID(entry.FromPlayer))
		}
		sort.Slice(entries, func(left, right int) bool { return entries[left].Time > entries[right].Time })
		profiles, err := c.Directory.ProfilesTx(ctx, scope.Tx, froms)
		if err != nil {
			return err
		}
		out = make([]any, 0, len(entries))
		for _, entry := range entries {
			out = append(out, map[string]any{
				"from_player":   entry.FromPlayer,
				"items":         entry.Items,
				"nums":          entry.Nums,
				"player_info":   playerInfo(profiles[identity.PlayerID(entry.FromPlayer)]),
				"send_point":    entry.SendPoint,
				"receive_point": entry.ReceivePoint,
				"time":          entry.Time,
			})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if out == nil {
		out = []any{}
	}
	return out, nil
}

// PartySendRank serves MID 3074.
func (c *Child) PartySendRank(ctx context.Context, actor identity.ActorContext, op operation.Context) (map[string]any, error) {
	return c.rankReply(ctx, actor, op, d.PartySendPeriod)
}

// PartyPlayerInfo serves MID 3075: the recipient's today-received points,
// capped at the 500 point extra-award room.
func (c *Child) PartyPlayerInfo(ctx context.Context, actor identity.ActorContext, playerID identity.PlayerID, op operation.Context) (map[string]any, error) {
	if !c.readReady() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() || !playerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	at, err := c.Clock.Now(ctx)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	err = c.readRun(ctx, op, func(ctx context.Context, scope tx.Scope) error {
		occurrence, err := c.openOccurrence(ctx, scope.Tx, actor.LogicalServerID, at)
		if err != nil {
			return err
		}
		_, today, err := c.partyReceived(ctx, scope.Tx, playerID, occurrence.ID, at)
		if err != nil {
			return err
		}
		profiles, err := c.Directory.ProfilesTx(ctx, scope.Tx, []identity.PlayerID{playerID})
		if err != nil {
			return err
		}
		profile := profiles[playerID]
		point := today
		if point > d.PartyExtraPointRoom {
			point = d.PartyExtraPointRoom
		}
		out = map[string]any{
			"player_info": map[string]any{"player_id": int64(playerID), "player_name": profile.Name},
			"point":       point,
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// PartyCollectionInfo serves MID 3076 from the player's inventory stacks.
func (c *Child) PartyCollectionInfo(ctx context.Context, actor identity.ActorContext, op operation.Context) (map[string]any, error) {
	if !c.readReady() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	at, err := c.Clock.Now(ctx)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	err = c.readRun(ctx, op, func(ctx context.Context, scope tx.Scope) error {
		occurrence, err := c.openOccurrence(ctx, scope.Tx, actor.LogicalServerID, at)
		if err != nil {
			return err
		}
		stacks, err := c.Inventory.ListStacksTx(ctx, scope.Tx, actor.PlayerID)
		if err != nil {
			return err
		}
		owned := make(map[int64]bool, len(stacks))
		for _, stack := range stacks {
			if stack.Quantity > 0 {
				owned[stack.ItemID] = true
			}
		}
		status := make([]int64, 0, len(d.PartyGifts))
		for _, itemID := range d.PartyGiftItems() {
			status = append(status, flag(owned[itemID]))
		}
		party, _, err := c.loadParty(ctx, scope.Tx, actor.PlayerID, occurrence.ID)
		if err != nil {
			return err
		}
		out = map[string]any{"collect_status": status, "is_award": flag(party.CollectionAwarded)}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// RandomPlayers serves MID 3078: a bare array of server players.
func (c *Child) RandomPlayers(ctx context.Context, actor identity.ActorContext, op operation.Context) (any, error) {
	if !c.readReady() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	at, err := c.Clock.Now(ctx)
	if err != nil {
		return nil, err
	}
	var out []any
	err = c.readRun(ctx, op, func(ctx context.Context, scope tx.Scope) error {
		if _, err := c.openOccurrence(ctx, scope.Tx, actor.LogicalServerID, at); err != nil {
			return err
		}
		ids, err := c.Directory.ServerPlayerIDsTx(ctx, scope.Tx, actor.LogicalServerID, d.RandomPlayerPage)
		if err != nil {
			return err
		}
		profiles, err := c.Directory.ProfilesTx(ctx, scope.Tx, ids)
		if err != nil {
			return err
		}
		out = make([]any, 0, len(ids))
		for _, id := range ids {
			if id == actor.PlayerID {
				continue
			}
			out = append(out, map[string]any{"player_info": playerInfo(profiles[id])})
			if int64(len(out)) >= d.RandomPlayerLimit {
				break
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if out == nil {
		out = []any{}
	}
	return out, nil
}
