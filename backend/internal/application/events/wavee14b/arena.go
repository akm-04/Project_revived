package wavee14b

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	ca "gxb.local/backend/v2/internal/application/characterasset"
	"gxb.local/backend/v2/internal/application/combat"
	appevents "gxb.local/backend/v2/internal/application/events"
	gen "gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/application/playerroot"
	cd "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee14b"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/policy"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const (
	// SnowBrawlMode is the combat mode event 1132 registers.
	SnowBrawlMode cd.ModeKey = "EVT_1132_SNOW_BRAWL"
	// snowBrawlFamily is the locator family of the mode.
	snowBrawlFamily = "SNOW_BRAWL"
	// snowBrawlTerminalKind is the terminal kind 2536 writes.
	snowBrawlTerminalKind = "SNOW_BRAWL_SETTLED"
	// snowBrawlGeneration is the resolver generation prefix.
	snowBrawlGeneration = "events.snow_brawl"
	// fightResultWindow bounds a fight whose resolver is slow.
	fightResultWindow = time.Hour
)

// Combat is the narrow combat-owner seam the fight uses.
type Combat interface {
	StartTx(context.Context, tx.Tx, ca.CoherentReadScope, combat.StartRequest) (combat.Started, error)
	Resolve(context.Context, operation.Context, ids.UUID) (combat.Resolved, error)
	TerminalTx(context.Context, tx.Tx, combat.TerminalRequest) (combat.Settled, error)
}

// Fence proves the actor's identity fence is current.
type Fence interface {
	FenceActorTx(context.Context, tx.Tx, identity.ActorContext, time.Time) error
}

// Players locks the player roots a settlement touches.
type Players interface {
	LockPlayerRootsTx(context.Context, tx.Tx, identity.LogicalServerID, []identity.PlayerID) ([]playerroot.Root, error)
}

// Content pins the exact content revision a battle freezes.
type Content interface {
	ActiveRevision(context.Context, tx.Queryer) (string, error)
}

// SnowBrawlTransformID is the combat resolver transform that adds both sides'
// Snowman main-role fighters and effect buffs.
const SnowBrawlTransformID = "SNOW_BRAWL_MAIN_ROLE_V1"

// SnowBrawlModeRegistration is the combat tuple event 1132 declares.
func SnowBrawlModeRegistration() cd.ModeRegistration {
	return cd.ModeRegistration{
		Key: SnowBrawlMode, Family: snowBrawlFamily, DisplayName: "Snow Brawl",
		Trust: cd.ServerReport, OnChoiceChange: cd.ChoiceReplaysFrozen,
		Replay:    cd.ReplaySpec{Response: cd.ReplayStoredReport},
		Transform: SnowBrawlTransformID,
		Producer:  cd.ProducerProfileID,
	}
}

// Match serves MID 2534 SNOW_ACTIVITY_MATCH_ENEMY: it records up to three
// opponents and returns their display rows.
func (c *Child) Match(ctx context.Context, actor identity.ActorContext, op operation.Context) (map[string]any, error) {
	if !c.ready() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	return c.run(ctx, actor, op, d.ActivityID, matchAction, matchSchema, json.RawMessage(`{}`), c.matchBody)
}

func (c *Child) matchBody(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
	if err := c.requireRunning(scope); err != nil {
		return nil, err
	}
	state, stored, err := c.stateTx(ctx, scope)
	if err != nil {
		return nil, err
	}
	ranks, err := c.Board.WaveE14BPointRankTx(ctx, scope.Tx, scope.Occurrence.ID, d.PointPeriod, d.RankLimit)
	if err != nil {
		return nil, err
	}
	enemies, infos, err := c.matchRows(ctx, scope.Tx, scope.Occurrence.ID, ranks, scope.Actor)
	if err != nil {
		return nil, err
	}
	next := d.SetEnemies(state, enemies)
	if err := c.saveState(ctx, scope, next, stored); err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"match_infos": infos})
}

// matchRows picks up to MatchCount opponents: the nearest ranked players who
// are not the actor, then deterministic robots while the board is short.
func (c *Child) matchRows(ctx context.Context, q tx.Queryer, occurrenceID int64, ranks []appevents.RankEntry, actor identity.ActorContext) ([]int64, []map[string]any, error) {
	enemies := make([]int64, 0, d.MatchCount)
	infos := make([]map[string]any, 0, d.MatchCount)
	for _, entry := range ranks {
		if len(enemies) >= d.MatchCount {
			break
		}
		if entry.PlayerID == actor.PlayerID {
			continue
		}
		profiles, err := c.Profiles.ProfilesTx(ctx, q, []identity.PlayerID{entry.PlayerID})
		if err != nil {
			return nil, nil, err
		}
		profile := profiles[entry.PlayerID]
		enemyState, err := c.enemyState(ctx, q, occurrenceID, int64(entry.PlayerID))
		if err != nil {
			return nil, nil, err
		}
		enemies = append(enemies, int64(entry.PlayerID))
		infos = append(infos, map[string]any{
			"player_info":     map[string]any{"player_id": int64(entry.PlayerID), "player_name": profile.Name, "region": int64(actor.LogicalServerID)},
			"rank_info":       map[string]any{"point": entry.Score},
			"act_info":        map[string]any{"effect_id": enemyState.EffectID},
			"act_partner_lev": enemyState.Level,
		})
	}
	for index := len(enemies); index < d.MatchCount; index++ {
		robotID := -int64(index + 1)
		robot := robotState(robotID)
		enemies = append(enemies, robotID)
		infos = append(infos, map[string]any{
			"player_info":     map[string]any{"player_id": robotID, "player_name": robotName(robotID), "region": int64(actor.LogicalServerID)},
			"rank_info":       map[string]any{"point": robot.Point},
			"act_info":        map[string]any{"effect_id": robot.EffectID},
			"act_partner_lev": robot.Level,
		})
	}
	return enemies, infos, nil
}

// EnemyInfo serves MID 2535 SNOW_ACTIVITY_GET_ENEMY_INFO.
func (c *Child) EnemyInfo(ctx context.Context, actor identity.ActorContext, request EnemyRequest, op operation.Context) (map[string]any, error) {
	if !c.readReady() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() || request.ActivityID != d.ActivityID || request.EnemyID == 0 {
		return nil, appevents.ErrUnavailable
	}
	at, err := c.Clock.Now(ctx)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	_, err = c.Reads.Run(ctx, op, appi5.DefaultProfile(), tx.Options{Isolation: tx.RepeatableRead, ReadOnly: true}, tx.RetryPolicy{MaxAttempts: 1}, nil,
		func(ctx context.Context, scope tx.Scope) error {
			occurrence, err := c.activeOccurrence(ctx, scope.Tx, actor.LogicalServerID, at)
			if err != nil {
				return err
			}
			state, _, err := c.loadState(ctx, scope.Tx, actor.PlayerID, occurrence.ID)
			if err != nil {
				return err
			}
			if !state.EnemyAllowed(request.EnemyID) {
				return refused("the enemy is not a current match")
			}
			enemy, err := c.enemyState(ctx, scope.Tx, occurrence.ID, request.EnemyID)
			if err != nil {
				return err
			}
			out = enemyInfoBody(enemy, request.EnemyID)
			return nil
		})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// enemyInfoBody is the MID 2535 reply: the defender's equalized heroes and the
// snowman partner the client populates.
func enemyInfoBody(enemy d.State, enemyID int64) map[string]any {
	enemy = enemy.Normalize()
	heroes := make([]any, 0, len(enemy.Defense))
	for _, heroID := range enemy.Defense {
		heroes = append(heroes, d.HeroTemplate(heroID, enemy.Level, enemy.Color))
	}
	return map[string]any{"hero_infos": heroes, "act_partner_info": partnerInfo(enemy, enemyID)}
}

// RankList serves MID 2538 SNOW_ACTIVITY_RANK_LIST.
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
			occurrence, err := c.activeOccurrence(ctx, scope.Tx, actor.LogicalServerID, at)
			if err != nil {
				return err
			}
			state, _, err := c.loadState(ctx, scope.Tx, actor.PlayerID, occurrence.ID)
			if err != nil {
				return err
			}
			ranks, err := c.Board.WaveE14BPointRankTx(ctx, scope.Tx, occurrence.ID, d.PointPeriod, d.RankLimit)
			if err != nil {
				return err
			}
			rank := int64(0)
			for _, entry := range ranks {
				if entry.PlayerID == actor.PlayerID {
					rank = entry.Rank
					break
				}
			}
			if rank == 0 {
				rank, err = c.Board.WaveE14BPlayerPointRankTx(ctx, scope.Tx, occurrence.ID, d.PointPeriod, actor.PlayerID)
				if err != nil {
					return err
				}
			}
			out, err = c.rankBody(ctx, scope.Tx, ranks, state, rank)
			return err
		})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (c *Child) rankBody(ctx context.Context, q tx.Queryer, ranks []appevents.RankEntry, state d.State, rank int64) (map[string]any, error) {
	players := make([]identity.PlayerID, 0, len(ranks))
	for _, entry := range ranks {
		players = append(players, entry.PlayerID)
	}
	profiles, err := c.Profiles.ProfilesTx(ctx, q, players)
	if err != nil {
		return nil, err
	}
	rows := make([]any, 0, len(ranks))
	for _, entry := range ranks {
		profile := profiles[entry.PlayerID]
		rows = append(rows, map[string]any{
			"player_id": int64(entry.PlayerID), "player_name": profile.Name, "point": entry.Score,
			"lev": profile.Level, "conquer_lev": profile.ConquerLevel, "conquer_loop_id": profile.ConquerLoopID,
			"avatar_id": profile.AvatarID, "avatar_frame_id": profile.AvatarFrameID,
		})
	}
	return map[string]any{
		"my_rank":   map[string]any{"score": state.Point, "rank": rank},
		"rank_list": rows,
	}, nil
}

// BattleRecords serves MID 2539 SNOW_ACTIVITY_BATTLE_RECORDS.
func (c *Child) BattleRecords(ctx context.Context, actor identity.ActorContext, op operation.Context) (map[string]any, error) {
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
			occurrence, err := c.activeOccurrence(ctx, scope.Tx, actor.LogicalServerID, at)
			if err != nil {
				return err
			}
			rows, err := c.Claims.RecentClaimsTx(ctx, scope.Tx, int64(actor.PlayerID), occurrence.ID, d.RecordPeriod, d.RecordsKept)
			if err != nil {
				return err
			}
			records := make([]any, 0, len(rows))
			for _, row := range rows {
				var record d.Record
				if err := json.Unmarshal(row.AwardBody, &record); err != nil {
					return err
				}
				records = append(records, recordReply(record))
			}
			out = map[string]any{"battle_records": records}
			return nil
		})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// recordReply is the nested row SnowRecordsWindow.lua reads.
func recordReply(record d.Record) map[string]any {
	return map[string]any{
		"attack_player_info":  map[string]any{"player_id": record.AttackPlayerID, "player_name": record.AttackName, "region": record.AttackRegion, "lev": record.AttackLevel},
		"defense_player_info": map[string]any{"player_id": record.DefensePlayerID, "player_name": record.DefenseName, "region": record.DefenseRegion, "lev": record.DefenseLevel},
		"attack_act_info":     map[string]any{"effect_id": record.AttackEffectID},
		"defense_act_info":    map[string]any{"effect_id": record.DefenseEffectID},
		"is_win":              record.IsWin,
		"time":                record.Time,
		"report_key":          strconv.FormatInt(record.ReportKey, 10),
	}
}

// ReplayReport serves MID 2540 SNOW_ACTIVITY_GET_REPORT from the stored report
// row. It is not named GetReport because the system map resolves interface
// methods by name and would credit illusion's and adventure's GetReport routes
// to this function.
func (c *Child) ReplayReport(ctx context.Context, actor identity.ActorContext, reportKey string, op operation.Context) (map[string]any, error) {
	if !c.readReady() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	tier, ok := parseKey(reportKey)
	if !ok {
		return nil, appevents.ErrClaimMalformed
	}
	at, err := c.Clock.Now(ctx)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	_, err = c.Reads.Run(ctx, op, appi5.DefaultProfile(), tx.Options{Isolation: tx.RepeatableRead, ReadOnly: true}, tx.RetryPolicy{MaxAttempts: 1}, nil,
		func(ctx context.Context, scope tx.Scope) error {
			occurrence, err := c.activeOccurrence(ctx, scope.Tx, actor.LogicalServerID, at)
			if err != nil {
				return err
			}
			claim, err := c.Claims.ClaimTx(ctx, scope.Tx, int64(actor.PlayerID), occurrence.ID, tier, d.ReportPeriod)
			if err != nil {
				return err
			}
			if claim == nil {
				return refused("the report is not stored")
			}
			var stored struct {
				Report string `json:"report"`
			}
			if err := json.Unmarshal(claim.AwardBody, &stored); err != nil {
				return err
			}
			out = map[string]any{"report": stored.Report}
			return nil
		})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// FightResult serves MID 2536 SNOW_ACTIVITY_FIGHT_RESULT in the two-transaction
// shape: a serializable START that freezes the report, the resolver outside any
// lock, then the receipt-bound settlement that consumes the challenge item,
// advances the point board and stores the replayable report.
func (c *Child) FightResult(ctx context.Context, actor identity.ActorContext, request FightRequest, op operation.Context) (Response, error) {
	if !c.ready() || c.Combat == nil || c.Fence == nil || c.Players == nil || c.Content == nil ||
		!actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() || request.ActivityID != d.ActivityID || op.ID.IsZero() {
		return Response{}, appevents.ErrUnavailable
	}
	if err := d.ValidateFormation(request.Formation); err != nil {
		return Response{}, ruleError(err)
	}
	if request.EnemyID == 0 {
		return Response{}, appevents.ErrClaimMalformed
	}
	op, err := c.pin(ctx, op)
	if err != nil {
		return Response{}, err
	}
	var stage fightStage
	var started combat.Started
	if _, _, err := c.Timed.Run(ctx, op, fightProfile(), tx.Options{Isolation: tx.Serializable}, fightRetry(), nil, func(ctx context.Context, sc gen.TimedScope) error {
		occurrence, err := c.activeOccurrence(ctx, sc.Tx, actor.LogicalServerID, sc.Operation.DecisionAt())
		if err != nil {
			return err
		}
		if err := c.Fence.FenceActorTx(ctx, sc.Tx, actor, sc.Operation.DecisionAt()); err != nil {
			return err
		}
		if _, err := c.Players.LockPlayerRootsTx(ctx, sc.Tx, actor.LogicalServerID, []identity.PlayerID{actor.PlayerID}); err != nil {
			return err
		}
		state, _, err := c.loadState(ctx, sc.Tx, actor.PlayerID, occurrence.ID)
		if err != nil {
			return err
		}
		if !state.EnemyAllowed(request.EnemyID) {
			return refused("the enemy is not a current match")
		}
		enemy, err := c.enemyState(ctx, sc.Tx, occurrence.ID, request.EnemyID)
		if err != nil {
			return err
		}
		revision, _ := sc.Operation.Operation().Policies.Get("content")
		coherent, err := ca.NewCoherentReadScope(tx.Scope{Tx: sc.Tx, Operation: sc.Operation.Operation(), Attempt: sc.Attempt, Options: sc.Options}, revision, sc.Operation.DecisionAt())
		if err != nil {
			return err
		}
		startRequest, err := c.fightStartRequest(sc, actor, op, occurrence, state, enemy, request)
		if err != nil {
			return err
		}
		started, err = c.Combat.StartTx(ctx, sc.Tx, coherent, startRequest)
		if err != nil {
			return err
		}
		stage = fightStage{occurrenceID: occurrence.ID, locator: startRequest.Locator, attempt: started.Attempt.ID, request: request}
		return nil
	}); err != nil {
		return Response{}, err
	}
	resolved, err := c.Combat.Resolve(ctx, op, started.Attempt.ID)
	if err != nil {
		return Response{}, err
	}
	star := resolved.Resolution.Outcome.Star
	var out map[string]any
	if _, _, err := c.Timed.Run(ctx, op, fightProfile(), tx.Options{Isolation: tx.Serializable}, fightRetry(), nil, func(ctx context.Context, sc gen.TimedScope) error {
		occurrence, err := c.activeOccurrence(ctx, sc.Tx, actor.LogicalServerID, sc.Operation.DecisionAt())
		if err != nil {
			return err
		}
		if err := c.Fence.FenceActorTx(ctx, sc.Tx, actor, sc.Operation.DecisionAt()); err != nil {
			return err
		}
		if _, err := c.Players.LockPlayerRootsTx(ctx, sc.Tx, actor.LogicalServerID, []identity.PlayerID{actor.PlayerID}); err != nil {
			return err
		}
		settled, err := c.Combat.TerminalTx(ctx, sc.Tx, combat.TerminalRequest{
			Locator: stage.locator, GenerationRef: stage.generationRef(), TerminalKind: snowBrawlTerminalKind,
			SemanticReceiptID: snowBrawlSemantic(op, stage.attempt), At: sc.Operation.DecisionAt(),
		})
		if err != nil {
			return err
		}
		if _, err := c.Costs.DebitMaterialCostTx(ctx, sc.Tx, actor.PlayerID,
			appi5.MaterialCost{Stacks: []appi5.StackMaterialCost{{ItemID: d.ChallengeItemID, Amount: 1}}}, sc.Operation.Operation()); err != nil {
			return err
		}
		settledStar := settled.Resolution.Outcome.Star
		if settledStar > 0 {
			star = settledStar
		}
		out, err = c.settleFight(ctx, sc, actor, occurrence, stage, star, resolved.Report)
		return err
	}); err != nil {
		return Response{}, err
	}
	return Response{Body: out}, nil
}

type fightStage struct {
	occurrenceID int64
	locator      cd.Locator
	attempt      ids.UUID
	request      FightRequest
}

func (s fightStage) generationRef() string {
	return fmt.Sprintf("%s/%d", snowBrawlGeneration, s.occurrenceID)
}

func snowBrawlSemantic(op operation.Context, attempt ids.UUID) string {
	return fmt.Sprintf("snow-brawl:%s:%s", op.ID.String(), attempt.String())
}

// settleFight writes the point row, the record and the report, updates the
// state row, and builds the MID 2536 reply.
func (c *Child) settleFight(ctx context.Context, sc gen.TimedScope, actor identity.ActorContext, occurrence *events.Occurrence, stage fightStage, star int64, report []byte) (map[string]any, error) {
	state, stored, err := c.loadState(ctx, sc.Tx, actor.PlayerID, occurrence.ID)
	if err != nil {
		return nil, err
	}
	// The START cleared nothing; the settlement clears the match list. Re-check
	// it here so a duplicate or concurrent 2536 refuses before the challenge
	// item debit commits a second settlement.
	if !state.EnemyAllowed(stage.request.EnemyID) {
		return nil, refused("the fight was already settled")
	}
	enemy, err := c.enemyState(ctx, sc.Tx, occurrence.ID, stage.request.EnemyID)
	if err != nil {
		return nil, err
	}
	next := d.ApplyFight(state, star > 0)
	tier := fightTier(sc.Operation.DecisionAt(), stage.attempt)
	at := sc.Operation.DecisionAt()
	pointBody, err := json.Marshal(map[string]any{"point": next.Point})
	if err != nil {
		return nil, err
	}
	if _, _, err := c.Claims.InsertClaimTx(ctx, sc.Tx, appevents.Claim{
		PlayerID: int64(actor.PlayerID), OccurrenceID: occurrence.ID, Tier: tier,
		Period: d.PointPeriod, Choice: 1, ClaimedAt: at.UTC(),
		GrantReceipt: fmt.Sprintf("events:e14b:%d:%d:point:%d", occurrence.ID, int64(actor.PlayerID), tier),
		AwardBody:    pointBody, PayloadVersion: 1,
	}); err != nil {
		return nil, err
	}
	rank, err := c.Board.WaveE14BPlayerPointRankTx(ctx, sc.Tx, occurrence.ID, d.PointPeriod, actor.PlayerID)
	if err != nil {
		return nil, err
	}
	next.Rank = rank
	win := int64(0)
	if star > 0 {
		win = 1
	}
	record := d.Record{
		AttackPlayerID: int64(actor.PlayerID), AttackName: "", DefensePlayerID: stage.request.EnemyID, DefenseName: "",
		AttackEffectID: state.EffectID, DefenseEffectID: enemy.EffectID,
		AttackLevel: state.Level, DefenseLevel: enemy.Level,
		AttackRegion: int64(actor.LogicalServerID), DefenseRegion: int64(actor.LogicalServerID),
		IsWin: win, Time: at.Unix(), ReportKey: tier,
	}
	if profiles, err := c.Profiles.ProfilesTx(ctx, sc.Tx, []identity.PlayerID{actor.PlayerID}); err != nil {
		return nil, err
	} else {
		record.AttackName = profiles[actor.PlayerID].Name
	}
	if stage.request.EnemyID > 0 {
		if profiles, err := c.Profiles.ProfilesTx(ctx, sc.Tx, []identity.PlayerID{identity.PlayerID(stage.request.EnemyID)}); err != nil {
			return nil, err
		} else {
			record.DefenseName = profiles[identity.PlayerID(stage.request.EnemyID)].Name
		}
	} else {
		record.DefenseName = robotName(stage.request.EnemyID)
	}
	recordBody, err := json.Marshal(record)
	if err != nil {
		return nil, err
	}
	if _, _, err := c.Claims.InsertClaimTx(ctx, sc.Tx, appevents.Claim{
		PlayerID: int64(actor.PlayerID), OccurrenceID: occurrence.ID, Tier: tier,
		Period: d.RecordPeriod, Choice: 1, ClaimedAt: at.UTC(),
		GrantReceipt: fmt.Sprintf("events:e14b:%d:%d:record:%d", occurrence.ID, int64(actor.PlayerID), tier),
		AwardBody:    recordBody, PayloadVersion: 1,
	}); err != nil {
		return nil, err
	}
	reportBody, err := json.Marshal(map[string]any{"report": string(report), "star": star})
	if err != nil {
		return nil, err
	}
	if _, _, err := c.Claims.InsertClaimTx(ctx, sc.Tx, appevents.Claim{
		PlayerID: int64(actor.PlayerID), OccurrenceID: occurrence.ID, Tier: tier,
		Period: d.ReportPeriod, Choice: 1, ClaimedAt: at.UTC(),
		GrantReceipt: fmt.Sprintf("events:e14b:%d:%d:report:%d", occurrence.ID, int64(actor.PlayerID), tier),
		AwardBody:    reportBody, PayloadVersion: 1,
	}); err != nil {
		return nil, err
	}
	next.Enemies = nil
	if err := c.saveStateTx(ctx, sc.Tx, actor, occurrence.ID, next, stored, at); err != nil {
		return nil, err
	}
	return map[string]any{
		"arena_info":    arenaInfo(next),
		"battle_result": map[string]any{"battle_report": string(report)},
	}, nil
}

// fightStartRequest freezes both template teams. The attacker fields the
// snowman plus the chosen heroes equalized to its level and color; the defender
// fields the opponent snowman plus its defense formation, exactly the shapes
// SnowActivity.formatNewHeros prepares client-side.
func (c *Child) fightStartRequest(sc gen.TimedScope, actor identity.ActorContext, op operation.Context, occurrence *events.Occurrence, self, enemy d.State, request FightRequest) (combat.StartRequest, error) {
	teamA := make([]combat.Participant, 0, len(request.Formation))
	for _, heroID := range request.Formation {
		teamA = append(teamA, combat.Participant{Origin: cd.Template, Kind: cd.HeroActor, Identity: heroID, TemplateParams: d.HeroTemplate(heroID, self.Level, self.Color)})
	}
	defense := enemy.Defense
	if len(defense) == 0 {
		defense = []int64{10001001, 10001002}
	}
	teamB := make([]combat.Participant, 0, len(defense))
	for _, heroID := range defense {
		teamB = append(teamB, combat.Participant{Origin: cd.Template, Kind: cd.HeroActor, Identity: heroID, TemplateParams: d.HeroTemplate(heroID, enemy.Level, enemy.Color)})
	}
	var empty combat.StartRequest
	transformParams, err := json.Marshal(map[string]any{
		"main_role_a": map[string]any{"hero": d.PartnerTemplate(self), "effect_id": self.EffectID},
		"main_role_b": map[string]any{"hero": d.PartnerTemplate(enemy), "effect_id": enemy.EffectID},
	})
	if err != nil {
		return empty, err
	}
	fingerprint, err := fightFingerprint(op, request, occurrence.ID, self.Level, enemy.Level)
	if err != nil {
		return empty, err
	}
	locator := cd.Locator{DomainKind: snowBrawlFamily, AuthorityScope: strconv.FormatInt(occurrence.ID, 10), DomainLocator: op.ID.String()}
	return combat.StartRequest{
		Mode: SnowBrawlMode, Actor: actor, Locator: locator, GenerationRef: fightStage{occurrenceID: occurrence.ID}.generationRef(),
		StartFingerprint: fingerprint, ResultDeadline: sc.Operation.DecisionAt().Add(fightResultWindow),
		Battle: combat.BattleRequest{
			CampaignType: d.CampaignType, BattleID: d.BattleID, TeamA: teamA, WavesB: [][]combat.Participant{teamB},
			Context: &cd.BattleContext{Transform: SnowBrawlTransformID, Parameters: transformParams},
		},
	}, nil
}

func fightFingerprint(op operation.Context, request FightRequest, occurrenceID, selfLevel, enemyLevel int64) (string, error) {
	payload, err := cd.CanonicalJSON(map[string]any{
		"operation": op.ID.String(), "occurrence": occurrenceID, "enemy": request.EnemyID,
		"formation": request.Formation, "self_level": selfLevel, "enemy_level": enemyLevel,
	})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:]), nil
}

// fightTier is the record/report key: a millisecond stamp with a bounded low
// tag so two fights in the same millisecond still sort and replay.
func fightTier(at time.Time, attempt ids.UUID) int64 {
	sum := sha256.Sum256([]byte(attempt.String()))
	tag := int64(sum[0])<<8 | int64(sum[1])
	return at.UnixMilli()<<10 | (tag & 0x3FF)
}

// enemyState reads the opponent's snow brawl state; a negative id is a
// deterministic robot generated from the id.
func (c *Child) enemyState(ctx context.Context, q tx.Queryer, occurrenceID, enemyID int64) (d.State, error) {
	if enemyID < 0 {
		return robotState(enemyID), nil
	}
	state, _, err := c.loadState(ctx, q, identity.PlayerID(enemyID), occurrenceID)
	return state, err
}

func robotState(enemyID int64) d.State {
	n := -enemyID
	level := 40 + (n*13)%60
	state := d.NewState()
	state.Exp = d.ExpTotals[level-1]
	state.Point = d.DefaultPoint + (n*20)%200
	state.Defense = []int64{10001001, 10001002}
	return state.Normalize()
}

func robotName(enemyID int64) string {
	return fmt.Sprintf("Snowman Bot %d", -enemyID)
}

func partnerInfo(state d.State, playerID int64) map[string]any {
	state = state.Normalize()
	skillIDs := make([]any, 6)
	attrs := make([]any, d.AttrSlots)
	for index := range attrs {
		attrs[index] = state.PromoteAttrs[index]
	}
	return map[string]any{
		"player_id": playerID, "partner_id": d.PartnerID, "table_id": d.PartnerID,
		"star": int64(5), "lev": state.Level, "exp": state.Exp, "color": state.Color,
		"skill_ids": skillIDs, "promote_attrs": attrs,
	}
}

// saveStateTx is saveState for the TimedScope settlement path.
func (c *Child) saveStateTx(ctx context.Context, t tx.Tx, actor identity.ActorContext, occurrenceID int64, state d.State, stored *appevents.Claim, at time.Time) error {
	body, err := json.Marshal(state.Normalize())
	if err != nil {
		return err
	}
	if stored != nil {
		stored.PayloadVersion = 1
		return c.Claims.UpdateClaimReplyTx(ctx, t, *stored, body)
	}
	claim := appevents.Claim{
		PlayerID: int64(actor.PlayerID), OccurrenceID: occurrenceID, Tier: 1,
		Period: d.StatePeriod, Choice: 1, ClaimedAt: at.UTC(),
		GrantReceipt: fmt.Sprintf("events:e14b:%d:%d:state", occurrenceID, int64(actor.PlayerID)),
		AwardBody:    body, PayloadVersion: 1,
	}
	inserted, won, err := c.Claims.InsertClaimTx(ctx, t, claim)
	if err != nil {
		return err
	}
	if !won {
		inserted.PayloadVersion = 1
		return c.Claims.UpdateClaimReplyTx(ctx, t, inserted, body)
	}
	return nil
}

func (c *Child) pin(ctx context.Context, op operation.Context) (operation.Context, error) {
	if _, bound := op.Policies.Get("content"); bound {
		return op, nil
	}
	revision, err := c.Content.ActiveRevision(ctx, c.Fresh)
	if err != nil {
		return op, err
	}
	op.Policies, err = policy.NewSet(append(op.Policies.Refs(), policy.Ref{Name: "content", Version: revision})...)
	return op, err
}

func fightProfile() tx.Profile {
	return tx.Profile{Name: "events-snow-brawl", AcquireTimeout: 2 * time.Second, LockTimeout: 5 * time.Second, StatementTimeout: 10 * time.Second, TransactionTimeout: 30 * time.Second, CleanupTimeout: 2 * time.Second, ReconcileTimeout: 10 * time.Second, OperationTimeout: 60 * time.Second}
}

func fightRetry() tx.RetryPolicy {
	return tx.RetryPolicy{MaxAttempts: 6, RetryDefiniteAbort: true, DefiniteAbortBackoffBase: 20 * time.Millisecond, DefiniteAbortBackoffMax: 160 * time.Millisecond}
}
