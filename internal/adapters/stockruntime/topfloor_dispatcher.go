package stockruntime

import (
	"context"
	"strconv"
	"strings"

	rt "gxb.local/backend/v2/internal/application/realtimeauth"
	app "gxb.local/backend/v2/internal/application/topfloor"
	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/identity"
	d "gxb.local/backend/v2/internal/domain/topfloor"
	"gxb.local/backend/v2/internal/foundation/operation"
	projection "gxb.local/backend/v2/internal/projection/topfloor"
	"gxb.local/backend/v2/internal/protocol/httpedge"
)

// Top Floor stock MIDs (src_64 mid.lua); 274/275/277/279 and ARENA_MODE stay
// unregistered here. 276 is registered through TournamentMIDs.
var TopFloorMIDs = []uint16{272, 273, 278, 280, 281, 288, 289, 290, 291, 292, 293, 294}

type TopFloorPort interface {
	Load(context.Context, identity.ActorContext, operation.Context) (app.ArenaView, error)
	Refresh(context.Context, identity.ActorContext, operation.Context) (app.ArenaView, error)
	SaveDefense(context.Context, identity.ActorContext, []int64, int64, operation.Context) error
	SealHero(context.Context, identity.ActorContext, int64, operation.Context) error
	PreFight(context.Context, identity.ActorContext, int64, operation.Context) error
	Start(context.Context, identity.ActorContext, app.StartCommand, operation.Context) (app.FightView, error)
	BuyTicket(context.Context, identity.ActorContext, operation.Context) (d.Player, error)
	ResetTimer(context.Context, identity.ActorContext, operation.Context) (d.Player, error)
	Records(context.Context, identity.ActorContext) ([]app.RecordView, error)
	RecordReplay(context.Context, int64) (app.RecordReplay, error)
	Report(context.Context, string, operation.Context) ([]byte, error)
	RecordInfo(context.Context, identity.ActorContext, int64) (app.RecordInfo, d.Record, error)
	Formation(context.Context, identity.ActorContext, int64, operation.Context) (d.Display, error)
}

type TopFloorDispatcher struct {
	Authority rt.GameplayAuthorityPort
	Service   TopFloorPort
}

func topFloorInteger(p map[string]any, key string, required bool) (int64, bool) {
	raw, present := p[key]
	if !present || raw == nil {
		return 0, !required
	}
	n, err := feedbackInteger(raw, 0, 9007199254740991)
	return n, err == nil
}

// topFloorIdentifier reads a single rent id, which the client sends as
// tostring(getHeroID()) or tostring(getPetID()).
func topFloorIdentifier(raw any, required bool) (int64, bool) {
	if raw == nil {
		return 0, !required
	}
	if text, ok := raw.(string); ok {
		if text == "" {
			return 0, !required
		}
		n, err := strconv.ParseInt(text, 10, 64)
		return n, err == nil && n >= 0
	}
	n, err := feedbackInteger(raw, 0, 9007199254740991)
	return n, err == nil
}

// topFloorFormation reads getFormationStr's "id|id|..." (a single hero may arrive as a number).
func topFloorFormation(raw any) ([]int64, bool) {
	text, ok := raw.(string)
	if !ok {
		n, err := feedbackInteger(raw, 1, 9007199254740991)
		return []int64{n}, err == nil
	}
	out := []int64{}
	for _, part := range strings.Split(text, "|") {
		n, err := strconv.ParseInt(part, 10, 64)
		if err != nil {
			return nil, false
		}
		out = append(out, n)
	}
	return out, true
}

func (t TopFloorDispatcher) Dispatch(ctx context.Context, req httpedge.DispatchRequest) httpedge.Response {
	a, fail := (HeroDispatcher{Authority: t.Authority}).actor(ctx, req)
	if fail != nil {
		return *fail
	}
	if t.Service == nil {
		return failureReply(defect(nil))
	}
	p, op := req.Envelope.Params, req.Envelope.Operation
	switch req.Envelope.MID {
	case 272, 273:
		if !onlyStockGameplayParams(p) {
			return badHero("invalid_top_floor_parameter")
		}
		load := t.Service.Load
		if req.Envelope.MID == 273 {
			load = t.Service.Refresh
		}
		v, err := load(ctx, a, op)
		if err != nil {
			return failTopFloor(err)
		}
		if req.Envelope.MID == 273 {
			return okI5(projection.Enemies(v.Enemies))
		}
		body := projection.Arena(v.Player, v.Rank, v.Enemies, v.ServerTime, v.SealHeroOpen)
		body["fight_times"] = v.WeeklyChallenges
		return okI5(body)
	case 278:
		raw, ok := p["heroIDs"].([]any)
		pet, petOK := topFloorInteger(p, "pet_id", false)
		if !onlyStockGameplayParams(p, "heroIDs", "pet_id") || !ok || !petOK {
			return badHero("invalid_top_floor_parameter")
		}
		heroes := []int64{}
		for _, x := range raw {
			n, err := feedbackInteger(x, 1, 9007199254740991)
			if err != nil {
				return badHero("invalid_top_floor_parameter")
			}
			heroes = append(heroes, n)
		}
		if err := t.Service.SaveDefense(ctx, a, heroes, pet, op); err != nil {
			return failTopFloor(err)
		}
		return okI5(map[string]any{})
	case 280:
		return t.start(ctx, a, p, op)
	case 281, 288:
		if !onlyStockGameplayParams(p) {
			return badHero("invalid_top_floor_parameter")
		}
		if req.Envelope.MID == 281 {
			player, err := t.Service.BuyTicket(ctx, a, op)
			if err != nil {
				return failTopFloor(err)
			}
			return okI5(projection.Ticket(player))
		}
		player, err := t.Service.ResetTimer(ctx, a, op)
		if err != nil {
			return failTopFloor(err)
		}
		return okI5(projection.ResetTimer(player))
	case 289:
		if _, replay := p["fighter_id"]; replay {
			fighter, fighterOK := topFloorInteger(p, "fighter_id", true)
			recordID, idOK := topFloorInteger(p, "id", true)
			if !onlyStockGameplayParams(p, "fighter_id", "id") || !fighterOK || !idOK {
				return badHero("invalid_top_floor_parameter")
			}
			value, err := t.Service.RecordReplay(ctx, recordID)
			if err != nil {
				return failTopFloor(err)
			}
			// An id owned by another player answers out of date, never their replay.
			if int64(value.Record.Owner) != fighter {
				value = app.RecordReplay{}
			}
			return okI5(projection.RecordReplay(value.Record, value.Self, value.Opponent, value.Report))
		}
		records, err := t.Service.Records(ctx, a)
		if err != nil {
			return failTopFloor(err)
		}
		rows := []projection.Record{}
		for _, r := range records {
			rows = append(rows, projection.Record{Mode: r.Mode, ID: r.Record.ID, Key: r.Record.AttemptID.String(), At: r.Record.At, Attack: r.Record.Attack, Win: r.Record.Win, Self: r.Self, Opponent: r.Opponent})
		}
		return okI5(projection.Records(rows))
	case 290:
		key, ok := p["report_key"].(string)
		if !onlyStockGameplayParams(p, "player_id", "report_key") || !ok {
			return badHero("invalid_top_floor_parameter")
		}
		report, err := t.Service.Report(ctx, key, op)
		if err != nil {
			return failTopFloor(err)
		}
		return okI5(projection.Report(report))
	case 291:
		id, ok := topFloorInteger(p, "other_player_id", true)
		if !onlyStockGameplayParams(p, "other_player_id") || !ok {
			return badHero("invalid_top_floor_parameter")
		}
		v, err := t.Service.Formation(ctx, a, id, op)
		if err != nil {
			return failTopFloor(err)
		}
		return okI5(projection.Formation(v))
	case 293:
		id, ok := topFloorInteger(p, "id", true)
		if !onlyStockGameplayParams(p, "id") || !ok {
			return badHero("invalid_top_floor_parameter")
		}
		info, _, err := t.Service.RecordInfo(ctx, a, id)
		if err != nil {
			return failTopFloor(err)
		}
		return okI5(projection.RecordInfo(info.Opponent, info.CanAvenge, info.AvengeType))
	case 294:
		enemy, ok := topFloorInteger(p, "enemy_id", false)
		if !onlyStockGameplayParams(p, "enemy_id") || !ok {
			return badHero("invalid_top_floor_parameter")
		}
		if err := t.Service.PreFight(ctx, a, enemy, op); err != nil {
			return failTopFloor(err)
		}
		return okI5(map[string]any{})
	case 292:
		table, ok := topFloorInteger(p, "table_id", true)
		if !onlyStockGameplayParams(p, "table_id") || !ok || table <= 0 {
			return badHero("invalid_top_floor_parameter")
		}
		if err := t.Service.SealHero(ctx, a, table, op); err != nil {
			return failTopFloor(err)
		}
		return okI5(map[string]any{})
	}
	return badHero("unsupported_top_floor_mid")
}

func (t TopFloorDispatcher) start(ctx context.Context, a identity.ActorContext, p map[string]any, op operation.Context) httpedge.Response {
	formation, formationOK := topFloorFormation(p["formation"])
	pet, petOK := topFloorInteger(p, "pet_id", false)
	enemy, enemyOK := topFloorInteger(p, "enemy_id", true)
	avenge, avengeOK := topFloorInteger(p, "is_avenge", false)
	campaign, campaignOK := topFloorInteger(p, "campaign_type", false)
	valid := formationOK && petOK && enemyOK && avengeOK && avenge <= 1 && campaignOK && (campaign == 0 || campaign == d.CampaignType)
	if !onlyStockGameplayParams(p, "pet_id", "campaign_id", "campaign_type", "formation", "enemy_id", "is_avenge") || !valid {
		return badHero("invalid_top_floor_parameter")
	}
	v, err := t.Service.Start(ctx, a, app.StartCommand{Formation: formation, PetID: pet, Enemy: enemy, Avenge: avenge == 1}, op)
	if err != nil {
		return failTopFloor(err)
	}
	return okI5(projection.Fight(v.Formation, v.Report, v.Win, v.AwardCrystal, v.Enemy))
}

// Stock message id 35026 is the rank-changed toast; no stock row describes a
// missing saved defense, so that refusal uses the D5 generic code.
const topFloorRankChangedError = 35026

// 31005 is client-proven: ArenaSelectTeamNewWindow.lua:397 shows
// CHANGE_SEAL_HERO_TIPS for this error_code; D5 registers it.
const topFloorSealHeroChangedError = 31005

var topFloorFailureRows = []failureRow{
	{match: d.ErrSealHeroChanged, class: failureRefusal, code: topFloorSealHeroChangedError},
	{match: d.ErrOfferStale, class: failureRefusal, code: topFloorRankChangedError},
	{match: d.ErrDefenseRequired, class: failureRefusal, code: unprovenRefusalCode},
	{match: d.ErrRefused, class: failureRefusal, code: unprovenRefusalCode},
	{match: d.ErrInvalid, class: failureMalformed, detail: "top_floor_request_refused"},
	{match: economy.ErrInsufficientBalance, class: failureRefusal, balance: true},
}

func failTopFloor(err error) httpedge.Response {
	return failureFromRows(topFloorFailureRows, err)
}
