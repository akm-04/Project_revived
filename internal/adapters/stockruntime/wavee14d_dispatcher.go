package stockruntime

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"

	appevents "gxb.local/backend/v2/internal/application/events"
	app "gxb.local/backend/v2/internal/application/events/wavee14d"
	rt "gxb.local/backend/v2/internal/application/realtimeauth"
	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/protocol/httpedge"
)

const (
	fifthAnniInfoMID              uint16 = 3040
	fifthAnniGachaLockMID         uint16 = 3041
	fifthAnniGachaDrawMID         uint16 = 3042
	fifthAnniGachaRefreshMID      uint16 = 3043
	fifthAnniGachaBuyMID          uint16 = 3044
	fifthAnniMonopolyMoveMID      uint16 = 3045
	fifthAnniBossStartMID         uint16 = 3046
	fifthAnniBossResultMID        uint16 = 3047
	fifthAnniBossBuyMID           uint16 = 3048
	fifthAnniBossAwardMID         uint16 = 3049
	fifthAnniBossAllAwardMID      uint16 = 3050
	fifthAnniBossRankMID          uint16 = 3051
	fifthAnniBossInfoMID          uint16 = 3052
	fifthAnniPartySendMID         uint16 = 3053
	fifthAnniPartyAwardMID        uint16 = 3054
	fifthAnniPartyAllAwardMID     uint16 = 3072
	fifthAnniPartyLogsMID         uint16 = 3073
	fifthAnniPartySendRankMID     uint16 = 3074
	fifthAnniPartyPlayerInfoMID   uint16 = 3075
	fifthAnniPartyCollectionMID   uint16 = 3076
	fifthAnniPartyCollectAwardMID uint16 = 3077
	fifthAnniPartyRandomMID       uint16 = 3078
)

// WaveE14DMIDs are the twenty-two dedicated wire surfaces of activity 1232.
var WaveE14DMIDs = []uint16{
	fifthAnniInfoMID, fifthAnniGachaLockMID, fifthAnniGachaDrawMID, fifthAnniGachaRefreshMID,
	fifthAnniGachaBuyMID, fifthAnniMonopolyMoveMID, fifthAnniBossStartMID, fifthAnniBossResultMID,
	fifthAnniBossBuyMID, fifthAnniBossAwardMID, fifthAnniBossAllAwardMID, fifthAnniBossRankMID,
	fifthAnniBossInfoMID, fifthAnniPartySendMID, fifthAnniPartyAwardMID, fifthAnniPartyAllAwardMID,
	fifthAnniPartyLogsMID, fifthAnniPartySendRankMID, fifthAnniPartyPlayerInfoMID,
	fifthAnniPartyCollectionMID, fifthAnniPartyCollectAwardMID, fifthAnniPartyRandomMID,
}

// WaveE14DPort is activity 1232's application surface.
type WaveE14DPort interface {
	Info(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	GachaLock(context.Context, identity.ActorContext, app.LockRequest, operation.Context) (map[string]any, error)
	GachaDraw(context.Context, identity.ActorContext, int64, operation.Context) (map[string]any, error)
	GachaRefresh(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	GachaBuy(context.Context, identity.ActorContext, int64, operation.Context) (map[string]any, error)
	MonopolyMove(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	BossStart(context.Context, identity.ActorContext, app.FightRequest, operation.Context) (map[string]any, error)
	BossResult(context.Context, identity.ActorContext, app.FightRequest, operation.Context) (map[string]any, error)
	BossBuy(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	BossAward(context.Context, identity.ActorContext, int64, operation.Context) (map[string]any, error)
	BossAllAward(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	BossRank(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	BossInfo(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	PartySend(context.Context, identity.ActorContext, app.SendRequest, operation.Context) (map[string]any, error)
	PartyAward(context.Context, identity.ActorContext, int64, operation.Context) (map[string]any, error)
	PartyAllAward(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	PartyLogs(context.Context, identity.ActorContext, operation.Context) (any, error)
	PartySendRank(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	PartyPlayerInfo(context.Context, identity.ActorContext, identity.PlayerID, operation.Context) (map[string]any, error)
	PartyCollectionInfo(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	PartyCollectionAward(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	RandomPlayers(context.Context, identity.ActorContext, operation.Context) (any, error)
}

// WaveE14DDispatcher serves activity 1232's MIDs.
type WaveE14DDispatcher struct {
	Authority rt.GameplayAuthorityPort
	Service   WaveE14DPort
}

func (d WaveE14DDispatcher) Dispatch(ctx context.Context, req httpedge.DispatchRequest) httpedge.Response {
	actor, fail := (HeroDispatcher{Authority: d.Authority}).actor(ctx, req)
	if fail != nil {
		return *fail
	}
	if d.Service == nil {
		return failureReply(defect(nil))
	}
	params, op := req.Envelope.Params, req.Envelope.Operation
	bad := badHero("wave_e14d_invalid_parameter")
	switch req.Envelope.MID {
	case fifthAnniInfoMID:
		if !onlyStockGameplayParams(params) {
			return bad
		}
		body, err := d.Service.Info(ctx, actor, op)
		return waveE14DObject(body, err)
	case fifthAnniGachaLockMID:
		request, ok := waveE14DLock(params)
		if !ok {
			return bad
		}
		body, err := d.Service.GachaLock(ctx, actor, request, op)
		return waveE14DObject(body, err)
	case fifthAnniGachaDrawMID:
		drawTime, ok := topFloorInteger(params, "draw_time", true)
		if !ok || (drawTime != 1 && drawTime != 10) || !onlyStockGameplayParams(params, "draw_time") {
			return bad
		}
		body, err := d.Service.GachaDraw(ctx, actor, drawTime, op)
		return waveE14DObject(body, err)
	case fifthAnniGachaRefreshMID:
		if !onlyStockGameplayParams(params) {
			return bad
		}
		body, err := d.Service.GachaRefresh(ctx, actor, op)
		return waveE14DObject(body, err)
	case fifthAnniGachaBuyMID:
		num, ok := topFloorInteger(params, "num", true)
		if !ok || (num != 1 && num != 10) || !onlyStockGameplayParams(params, "num") {
			return bad
		}
		body, err := d.Service.GachaBuy(ctx, actor, num, op)
		return waveE14DObject(body, err)
	case fifthAnniMonopolyMoveMID:
		if !onlyStockGameplayParams(params) {
			return bad
		}
		body, err := d.Service.MonopolyMove(ctx, actor, op)
		return waveE14DObject(body, err)
	case fifthAnniBossStartMID:
		request, ok := waveE14DFight(params, false)
		if !ok {
			return bad
		}
		body, err := d.Service.BossStart(ctx, actor, request, op)
		return waveE14DObject(body, err)
	case fifthAnniBossResultMID:
		request, ok := waveE14DFight(params, true)
		if !ok {
			return bad
		}
		body, err := d.Service.BossResult(ctx, actor, request, op)
		return waveE14DObject(body, err)
	case fifthAnniBossBuyMID:
		if !onlyStockGameplayParams(params) {
			return bad
		}
		body, err := d.Service.BossBuy(ctx, actor, op)
		return waveE14DObject(body, err)
	case fifthAnniBossAwardMID:
		awardID, ok := topFloorInteger(params, "award_id", true)
		if !ok || awardID < 1 || awardID > 8 || !onlyStockGameplayParams(params, "award_id") {
			return bad
		}
		body, err := d.Service.BossAward(ctx, actor, awardID, op)
		return waveE14DObject(body, err)
	case fifthAnniBossAllAwardMID:
		if !onlyStockGameplayParams(params) {
			return bad
		}
		body, err := d.Service.BossAllAward(ctx, actor, op)
		return waveE14DObject(body, err)
	case fifthAnniBossRankMID:
		if !onlyStockGameplayParams(params) {
			return bad
		}
		body, err := d.Service.BossRank(ctx, actor, op)
		return waveE14DObject(body, err)
	case fifthAnniBossInfoMID:
		if !onlyStockGameplayParams(params) {
			return bad
		}
		body, err := d.Service.BossInfo(ctx, actor, op)
		return waveE14DObject(body, err)
	case fifthAnniPartySendMID:
		request, ok := waveE14DSend(params)
		if !ok {
			return bad
		}
		body, err := d.Service.PartySend(ctx, actor, request, op)
		return waveE14DObject(body, err)
	case fifthAnniPartyAwardMID:
		awardID, ok := topFloorInteger(params, "award_id", true)
		if !ok || awardID < 1 || awardID > 8 || !onlyStockGameplayParams(params, "award_id") {
			return bad
		}
		body, err := d.Service.PartyAward(ctx, actor, awardID, op)
		return waveE14DObject(body, err)
	case fifthAnniPartyAllAwardMID:
		if !onlyStockGameplayParams(params) {
			return bad
		}
		body, err := d.Service.PartyAllAward(ctx, actor, op)
		return waveE14DObject(body, err)
	case fifthAnniPartyLogsMID:
		if !onlyStockGameplayParams(params) {
			return bad
		}
		value, err := d.Service.PartyLogs(ctx, actor, op)
		return waveE14DValue(value, err)
	case fifthAnniPartySendRankMID:
		if !onlyStockGameplayParams(params) {
			return bad
		}
		body, err := d.Service.PartySendRank(ctx, actor, op)
		return waveE14DObject(body, err)
	case fifthAnniPartyPlayerInfoMID:
		playerID, ok := topFloorInteger(params, "player_id", true)
		if !ok || playerID <= 0 || !onlyStockGameplayParams(params, "player_id") {
			return bad
		}
		body, err := d.Service.PartyPlayerInfo(ctx, actor, identity.PlayerID(playerID), op)
		return waveE14DObject(body, err)
	case fifthAnniPartyCollectionMID:
		if !onlyStockGameplayParams(params) {
			return bad
		}
		body, err := d.Service.PartyCollectionInfo(ctx, actor, op)
		return waveE14DObject(body, err)
	case fifthAnniPartyCollectAwardMID:
		if !onlyStockGameplayParams(params) {
			return bad
		}
		body, err := d.Service.PartyCollectionAward(ctx, actor, op)
		return waveE14DObject(body, err)
	case fifthAnniPartyRandomMID:
		if !onlyStockGameplayParams(params) {
			return bad
		}
		value, err := d.Service.RandomPlayers(ctx, actor, op)
		return waveE14DValue(value, err)
	}
	return bad
}

func waveE14DObject(body map[string]any, err error) httpedge.Response {
	if err != nil {
		return failureFromRows(waveE14DFailureRows, err)
	}
	return okI5(body)
}

func waveE14DValue(value any, err error) httpedge.Response {
	if err != nil {
		return failureFromRows(waveE14DFailureRows, err)
	}
	return httpedge.Response{HTTPStatus: http.StatusOK, JSON: value}
}

func waveE14DLock(params map[string]any) (app.LockRequest, bool) {
	pools := make([][]int64, 0, 3)
	for _, key := range []string{"pool_1", "pool_2", "pool_3"} {
		ids, ok := waveE14DPipe(params[key])
		if !ok {
			return app.LockRequest{}, false
		}
		pools = append(pools, ids)
	}
	if !onlyStockGameplayParams(params, "pool_1", "pool_2", "pool_3") {
		return app.LockRequest{}, false
	}
	return app.LockRequest{Pools: pools}, true
}

func waveE14DPipe(raw any) ([]int64, bool) {
	text, ok := raw.(string)
	if !ok || text == "" {
		return nil, false
	}
	out := make([]int64, 0, 8)
	for _, part := range strings.Split(text, "|") {
		value, err := strconv.ParseInt(part, 10, 64)
		if err != nil || value <= 0 {
			return nil, false
		}
		out = append(out, value)
	}
	return out, true
}

func waveE14DFight(params map[string]any, withDamage bool) (app.FightRequest, bool) {
	formation, ok := topFloorFormation(params["formation"])
	if !ok {
		return app.FightRequest{}, false
	}
	allowed := []string{"formation", "pet_id", "rent_pet_id", "rent_pet_player_id", "rent_formation", "rent_player_id"}
	if withDamage {
		allowed = append(allowed, "damage")
	}
	if !onlyStockGameplayParams(params, allowed...) || !waveE14DRent(params) {
		return app.FightRequest{}, false
	}
	if _, present := params["pet_id"]; present {
		if _, ok := topFloorInteger(params, "pet_id", false); !ok {
			return app.FightRequest{}, false
		}
	}
	request := app.FightRequest{Formation: formation}
	if withDamage {
		damage, ok := waveE14DDamage(params["damage"])
		if !ok {
			return app.FightRequest{}, false
		}
		request.Damage = damage
	}
	return request, true
}

func waveE14DRent(params map[string]any) bool {
	if !waveE14DPair(params, "rent_pet_id", "rent_pet_player_id") {
		return false
	}
	return waveE14DPair(params, "rent_formation", "rent_player_id")
}

func waveE14DPair(params map[string]any, idKey, playerKey string) bool {
	_, hasID := params[idKey]
	_, hasPlayer := params[playerKey]
	if hasID != hasPlayer {
		return false
	}
	if !hasID {
		return true
	}
	if _, ok := topFloorIdentifier(params[idKey], false); !ok {
		return false
	}
	_, ok := topFloorInteger(params, playerKey, false)
	return ok
}

func waveE14DDamage(raw any) (int64, bool) {
	value, err := strconv.ParseFloat(fmt.Sprint(raw), 64)
	if err != nil || math.IsNaN(value) || math.IsInf(value, 0) || value < 0 {
		return 0, false
	}
	if value >= 10000000 {
		return 10000000, true
	}
	return int64(value), true
}

func waveE14DSend(params map[string]any) (app.SendRequest, bool) {
	toPlayer, ok := topFloorInteger(params, "to_player", true)
	if !ok || toPlayer <= 0 {
		return app.SendRequest{}, false
	}
	ids, idsOK := waveE14DPipe(params["ids"])
	nums, numsOK := waveE14DPipe(params["nums"])
	if !idsOK || !numsOK || len(ids) != len(nums) {
		return app.SendRequest{}, false
	}
	showPoint, showOK := topFloorInteger(params, "show_point", true)
	if !showOK || !onlyStockGameplayParams(params, "to_player", "ids", "nums", "show_point") {
		return app.SendRequest{}, false
	}
	return app.SendRequest{ToPlayer: toPlayer, IDs: ids, Nums: nums, ShowPoint: showPoint}, true
}

var waveE14DFailureRows = []failureRow{
	{match: appevents.ErrClaimMalformed, class: failureMalformed, detail: "wave_e14d_invalid_parameter"},
	{match: appevents.ErrClaimRejected, class: failureRefusal, code: unprovenRefusalCode},
	{match: economy.ErrInsufficientBalance, class: failureRefusal, balance: true},
	{match: appevents.ErrUnavailable, class: failureUnavailable},
}
