package stockruntime

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"strconv"

	appevents "gxb.local/backend/v2/internal/application/events"
	app "gxb.local/backend/v2/internal/application/events/wavee14c"
	rt "gxb.local/backend/v2/internal/application/realtimeauth"
	"gxb.local/backend/v2/internal/domain/economy"
	d "gxb.local/backend/v2/internal/domain/events/wavee14c"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/protocol/httpedge"
)

const (
	// RagnarokInfoMID is MID 2928 RAGNAROK_INFO (mid.lua:1089).
	RagnarokInfoMID uint16 = 2928
	// RagnarokCampInfoMID is MID 2929 RAGNAROK_CAMP_INFO.
	RagnarokCampInfoMID uint16 = 2929
	// RagnarokStartFightMID is MID 2930 RAGNAROK_START_FIGHT.
	RagnarokStartFightMID uint16 = 2930
	// RagnarokFightResultMID is MID 2931 RAGNAROK_FIGHT_RESULT.
	RagnarokFightResultMID uint16 = 2931
	// RagnarokFirstEnterMID is MID 2932 RAGNAROK_FIRST_ENTER.
	RagnarokFirstEnterMID uint16 = 2932
	// RagnarokMissionInfoMID is MID 2933 RAGNAROK_MISSION_INFO.
	RagnarokMissionInfoMID uint16 = 2933
	// RagnarokMissionAwardMID is MID 2934 RAGNAROK_MISSION_AWARD.
	RagnarokMissionAwardMID uint16 = 2934
	// RagnarokMissionChatMID is MID 2935 RAGNAROK_MISSION_CHAT.
	RagnarokMissionChatMID uint16 = 2935
	// RagnarokGachaMID is MID 2936 RAGNAROK_GACHA.
	RagnarokGachaMID uint16 = 2936
	// RagnarokGetRoomListMID is MID 2937 RAGNAROK_GET_ROOM_LIST.
	RagnarokGetRoomListMID uint16 = 2937
	// RagnarokExchangeMID is MID 2938 RAGNAROK_EXCHANGE.
	RagnarokExchangeMID uint16 = 2938
	// RagnarokShopInfoMID is MID 2939 RAGNAROK_SHOP_INFO.
	RagnarokShopInfoMID uint16 = 2939
	// RagnarokSetRoomPublicMID is MID 2940 RAGNAROK_SET_ROOM_PUBLIC.
	RagnarokSetRoomPublicMID uint16 = 2940
	// RagnarokQuickJoinRoomMID is MID 2941 RAGNAROK_QUICK_JOIN_ROOM.
	RagnarokQuickJoinRoomMID uint16 = 2941
	// RagnarokBossInfoMID is MID 2944 RAGNAROK_BOSS_INFO.
	RagnarokBossInfoMID uint16 = 2944
	// RagnarokRankListMID is MID 2945 RAGNAROK_RANK_LIST.
	RagnarokRankListMID uint16 = 2945
	// RagnarokGetAwardMID is MID 2946 RAGNAROK_GET_AWARD.
	RagnarokGetAwardMID uint16 = 2946
	// RagnarokEnterSingleFightMID is MID 2947 RAGNAROK_ENTER_SINGLE_FIGHT.
	RagnarokEnterSingleFightMID uint16 = 2947
	// RagnarokStartSingleFightMID is MID 2948 RAGNAROK_START_SINGLE_FIGHT.
	RagnarokStartSingleFightMID uint16 = 2948
	// RagnarokSingleFightResultMID is MID 2949 RAGNAROK_SINGLE_FIGHT_RESULT.
	RagnarokSingleFightResultMID uint16 = 2949
	// RagnarokEndSingleFightMID is MID 2950 RAGNAROK_END_SINGLE_FIGHT.
	RagnarokEndSingleFightMID uint16 = 2950
	// RagnarokCreateRoomMID is MID 2951 RAGNAROK_CREATE_ROOM.
	RagnarokCreateRoomMID uint16 = 2951
	// RagnarokJoinRoomMID is MID 2952 RAGNAROK_JOIN_ROOM.
	RagnarokJoinRoomMID uint16 = 2952
	// RagnarokExitRoomMID is MID 2953 RAGNAROK_EXIT_ROOM.
	RagnarokExitRoomMID uint16 = 2953
	// RagnarokKickMemberMID is MID 2954 RAGNAROK_KICK_MEMBER.
	RagnarokKickMemberMID uint16 = 2954
	// RagnarokInviteFriendMID is MID 2955 RAGNAROK_INVITE_FRIEND.
	RagnarokInviteFriendMID uint16 = 2955
	// RagnarokEnterTeamFightMID is MID 2956 RAGNAROK_ENTER_TEAM_FIGHT.
	RagnarokEnterTeamFightMID uint16 = 2956
	// RagnarokStartTeamFightMID is MID 2957 RAGNAROK_START_TEAM_FIGHT.
	RagnarokStartTeamFightMID uint16 = 2957
	// RagnarokTeamFightResultMID is MID 2958 RAGNAROK_TEAM_FIGHT_RESULT.
	RagnarokTeamFightResultMID uint16 = 2958
	// RagnarokFinishTeamFightMID is MID 2959 RAGNAROK_FINISH_TEAM_FIGHT.
	RagnarokFinishTeamFightMID uint16 = 2959
)

// WaveE14CMIDs are the 30 dedicated wire surfaces of activity 1203.
var WaveE14CMIDs = []uint16{
	RagnarokInfoMID, RagnarokCampInfoMID, RagnarokStartFightMID, RagnarokFightResultMID,
	RagnarokFirstEnterMID, RagnarokMissionInfoMID, RagnarokMissionAwardMID, RagnarokMissionChatMID,
	RagnarokGachaMID, RagnarokGetRoomListMID, RagnarokExchangeMID, RagnarokShopInfoMID,
	RagnarokSetRoomPublicMID, RagnarokQuickJoinRoomMID, RagnarokBossInfoMID, RagnarokRankListMID,
	RagnarokGetAwardMID, RagnarokEnterSingleFightMID, RagnarokStartSingleFightMID, RagnarokSingleFightResultMID,
	RagnarokEndSingleFightMID, RagnarokCreateRoomMID, RagnarokJoinRoomMID, RagnarokExitRoomMID,
	RagnarokKickMemberMID, RagnarokInviteFriendMID, RagnarokEnterTeamFightMID, RagnarokStartTeamFightMID,
	RagnarokTeamFightResultMID, RagnarokFinishTeamFightMID,
}

// WaveE14CPort is activity 1203's application surface.
type WaveE14CPort interface {
	Info(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	CampInfo(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	StartFight(context.Context, identity.ActorContext, app.StartFightRequest, operation.Context) (map[string]any, error)
	FightResult(context.Context, identity.ActorContext, app.FightResultRequest, operation.Context) (map[string]any, error)
	FirstEnter(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	MissionInfo(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	MissionAward(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	MissionChat(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	Gacha(context.Context, identity.ActorContext, int64, operation.Context) (map[string]any, error)
	RoomList(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	Exchange(context.Context, identity.ActorContext, app.ExchangeRequest, operation.Context) (map[string]any, error)
	ShopInfo(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	SetRoomPublic(context.Context, identity.ActorContext, app.RoomRequest, operation.Context) (map[string]any, error)
	QuickJoinRoom(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	BossInfo(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	RankList(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	GetAward(context.Context, identity.ActorContext, app.GetAwardRequest, operation.Context) (map[string]any, error)
	EnterSingleFight(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	StartSingleFight(context.Context, identity.ActorContext, app.PosRequest, operation.Context) (map[string]any, error)
	SingleFightResult(context.Context, identity.ActorContext, app.PosRequest, operation.Context) (map[string]any, error)
	EndSingleFight(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	CreateRoom(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	JoinRoom(context.Context, identity.ActorContext, app.RoomRequest, operation.Context) (map[string]any, error)
	ExitRoom(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	KickMember(context.Context, identity.ActorContext, app.FriendRequest, operation.Context) (map[string]any, error)
	InviteFriend(context.Context, identity.ActorContext, app.FriendRequest, operation.Context) (map[string]any, error)
	EnterTeamFight(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	StartTeamFight(context.Context, identity.ActorContext, app.PosRequest, operation.Context) (map[string]any, error)
	TeamFightResult(context.Context, identity.ActorContext, app.PosRequest, operation.Context) (map[string]any, error)
	FinishTeamFight(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
}

// WaveE14CDispatcher serves MIDs 2928-2959.
type WaveE14CDispatcher struct {
	Authority rt.GameplayAuthorityPort
	Service   WaveE14CPort
}

func (d WaveE14CDispatcher) Dispatch(ctx context.Context, req httpedge.DispatchRequest) httpedge.Response {
	actor, fail := (HeroDispatcher{Authority: d.Authority}).actor(ctx, req)
	if fail != nil {
		return *fail
	}
	if d.Service == nil {
		return failureReply(defect(nil))
	}
	params, op := req.Envelope.Params, req.Envelope.Operation
	bad := badHero("wave_e14c_invalid_parameter")
	switch req.Envelope.MID {
	case RagnarokInfoMID:
		if !onlyStockGameplayParams(params) {
			return bad
		}
		return waveE14CRoute(d.Service.Info(ctx, actor, op))
	case RagnarokCampInfoMID:
		if !onlyStockGameplayParams(params) {
			return bad
		}
		return waveE14CRoute(d.Service.CampInfo(ctx, actor, op))
	case RagnarokMissionInfoMID:
		if !onlyStockGameplayParams(params) {
			return bad
		}
		return waveE14CRoute(d.Service.MissionInfo(ctx, actor, op))
	case RagnarokGetRoomListMID:
		if !onlyStockGameplayParams(params) {
			return bad
		}
		body, err := d.Service.RoomList(ctx, actor, op)
		if err != nil {
			return failureFromRows(waveE14CFailureRows, err)
		}
		return httpedge.Response{HTTPStatus: http.StatusOK, JSON: body["room_list"]}
	case RagnarokShopInfoMID:
		if !onlyStockGameplayParams(params) {
			return bad
		}
		return waveE14CRoute(d.Service.ShopInfo(ctx, actor, op))
	case RagnarokBossInfoMID:
		if !onlyStockGameplayParams(params) {
			return bad
		}
		return waveE14CRoute(d.Service.BossInfo(ctx, actor, op))
	case RagnarokRankListMID:
		if !onlyStockGameplayParams(params) {
			return bad
		}
		return waveE14CRoute(d.Service.RankList(ctx, actor, op))
	case RagnarokStartFightMID:
		request, ok := waveE14CStartFight(params)
		if !ok {
			return bad
		}
		return waveE14CRoute(d.Service.StartFight(ctx, actor, request, op))
	case RagnarokFightResultMID:
		request, ok := waveE14CFightResult(params)
		if !ok {
			return bad
		}
		return waveE14CRoute(d.Service.FightResult(ctx, actor, request, op))
	case RagnarokFirstEnterMID:
		if !onlyStockGameplayParams(params) {
			return bad
		}
		return waveE14CRoute(d.Service.FirstEnter(ctx, actor, op))
	case RagnarokMissionAwardMID:
		if !onlyStockGameplayParams(params) {
			return bad
		}
		return waveE14CRoute(d.Service.MissionAward(ctx, actor, op))
	case RagnarokMissionChatMID:
		if !onlyStockGameplayParams(params) {
			return bad
		}
		return waveE14CRoute(d.Service.MissionChat(ctx, actor, op))
	case RagnarokGachaMID:
		times, ok := topFloorInteger(params, "times", true)
		if !ok || !onlyStockGameplayParams(params, "times") {
			return bad
		}
		return waveE14CRoute(d.Service.Gacha(ctx, actor, times, op))
	case RagnarokExchangeMID:
		request, ok := waveE14CExchange(params)
		if !ok {
			return bad
		}
		return waveE14CRoute(d.Service.Exchange(ctx, actor, request, op))
	case RagnarokSetRoomPublicMID:
		public, ok := topFloorInteger(params, "public", true)
		if !ok || !onlyStockGameplayParams(params, "public") {
			return bad
		}
		return waveE14CRoute(d.Service.SetRoomPublic(ctx, actor, app.RoomRequest{IsPublic: public}, op))
	case RagnarokQuickJoinRoomMID:
		if !onlyStockGameplayParams(params) {
			return bad
		}
		return waveE14CRoute(d.Service.QuickJoinRoom(ctx, actor, op))
	case RagnarokGetAwardMID:
		request, ok := waveE14CGetAward(params)
		if !ok {
			return bad
		}
		return waveE14CRoute(d.Service.GetAward(ctx, actor, request, op))
	case RagnarokEnterSingleFightMID:
		if !onlyStockGameplayParams(params) {
			return bad
		}
		return waveE14CRoute(d.Service.EnterSingleFight(ctx, actor, op))
	case RagnarokStartSingleFightMID:
		request, ok := waveE14CPos(params)
		if !ok {
			return bad
		}
		return waveE14CRoute(d.Service.StartSingleFight(ctx, actor, request, op))
	case RagnarokSingleFightResultMID:
		request, ok := waveE14CResult(params)
		if !ok {
			return bad
		}
		return waveE14CRoute(d.Service.SingleFightResult(ctx, actor, request, op))
	case RagnarokEndSingleFightMID:
		if !onlyStockGameplayParams(params) {
			return bad
		}
		return waveE14CRoute(d.Service.EndSingleFight(ctx, actor, op))
	case RagnarokCreateRoomMID:
		if !onlyStockGameplayParams(params) {
			return bad
		}
		return waveE14CRoute(d.Service.CreateRoom(ctx, actor, op))
	case RagnarokJoinRoomMID:
		request, ok := waveE14CJoinRoom(params)
		if !ok {
			return bad
		}
		return waveE14CRoute(d.Service.JoinRoom(ctx, actor, request, op))
	case RagnarokExitRoomMID:
		if !onlyStockGameplayParams(params) {
			return bad
		}
		return waveE14CRoute(d.Service.ExitRoom(ctx, actor, op))
	case RagnarokKickMemberMID:
		request, ok := waveE14CFriend(params)
		if !ok {
			return bad
		}
		return waveE14CRoute(d.Service.KickMember(ctx, actor, request, op))
	case RagnarokInviteFriendMID:
		request, ok := waveE14CFriend(params)
		if !ok {
			return bad
		}
		return waveE14CRoute(d.Service.InviteFriend(ctx, actor, request, op))
	case RagnarokEnterTeamFightMID:
		if !onlyStockGameplayParams(params) {
			return bad
		}
		return waveE14CRoute(d.Service.EnterTeamFight(ctx, actor, op))
	case RagnarokStartTeamFightMID:
		request, ok := waveE14CPos(params)
		if !ok {
			return bad
		}
		return waveE14CRoute(d.Service.StartTeamFight(ctx, actor, request, op))
	case RagnarokTeamFightResultMID:
		request, ok := waveE14CResult(params)
		if !ok {
			return bad
		}
		return waveE14CRoute(d.Service.TeamFightResult(ctx, actor, request, op))
	case RagnarokFinishTeamFightMID:
		if !onlyStockGameplayParams(params) {
			return bad
		}
		return waveE14CRoute(d.Service.FinishTeamFight(ctx, actor, op))
	}
	return bad
}

func waveE14CRoute(body map[string]any, err error) httpedge.Response {
	if err != nil {
		return failureFromRows(waveE14CFailureRows, err)
	}
	return okI5(body)
}

func waveE14CStartFight(params map[string]any) (app.StartFightRequest, bool) {
	campaign, campaignOK := topFloorInteger(params, "campaign_id", true)
	formation, formationOK := topFloorFormation(params["formation"])
	pet, petOK := topFloorInteger(params, "pet_id", false)
	allowed := onlyStockGameplayParams(params, "campaign_id", "formation", "pet_id",
		"rent_pet_player", "rent_pet", "rent_player_id", "rent_formation", "rent_hero_player", "rent_hero_id", "tutor_rent_hero")
	if !allowed || !campaignOK || !formationOK || !petOK {
		return app.StartFightRequest{}, false
	}
	return app.StartFightRequest{CampaignID: campaign, Formation: formation, PetID: pet}, true
}

func waveE14CFightResult(params map[string]any) (app.FightResultRequest, bool) {
	campaign, campaignOK := topFloorInteger(params, "campaign_id", true)
	star, starOK := topFloorInteger(params, "star", true)
	partners, partnersErr := int64List(params, "partner_ids")
	pet, petOK := topFloorInteger(params, "pet_id", false)
	if !onlyStockGameplayParams(params, "campaign_id", "star", "partner_ids", "pet_id") ||
		!campaignOK || !starOK || partnersErr != nil || !petOK {
		return app.FightResultRequest{}, false
	}
	return app.FightResultRequest{CampaignID: campaign, Star: star, PartnerIDs: partners, PetID: pet}, true
}

func waveE14CExchange(params map[string]any) (app.ExchangeRequest, bool) {
	id, idOK := topFloorInteger(params, "id", true)
	num, numOK := topFloorInteger(params, "num", true)
	if !idOK || !numOK || !onlyStockGameplayParams(params, "id", "num") {
		return app.ExchangeRequest{}, false
	}
	return app.ExchangeRequest{ID: id, Num: num}, true
}

func waveE14CGetAward(params map[string]any) (app.GetAwardRequest, bool) {
	index, indexOK := topFloorInteger(params, "idx", true)
	num, numOK := topFloorInteger(params, "num", true)
	if !indexOK || !numOK || !onlyStockGameplayParams(params, "idx", "num") {
		return app.GetAwardRequest{}, false
	}
	return app.GetAwardRequest{Index: index, Num: num}, true
}

func waveE14CJoinRoom(params map[string]any) (app.RoomRequest, bool) {
	roomID, roomOK := topFloorInteger(params, "room_id", true)
	public, publicOK := topFloorInteger(params, "is_public", false)
	if !roomOK || !publicOK || !onlyStockGameplayParams(params, "room_id", "is_public") {
		return app.RoomRequest{}, false
	}
	return app.RoomRequest{RoomID: roomID, IsPublic: public}, true
}

func waveE14CFriend(params map[string]any) (app.FriendRequest, bool) {
	playerID, ok := topFloorInteger(params, "player_id", true)
	if !ok || !onlyStockGameplayParams(params, "player_id") {
		return app.FriendRequest{}, false
	}
	return app.FriendRequest{PlayerID: playerID}, true
}

func waveE14CPos(params map[string]any) (app.PosRequest, bool) {
	formation, formationOK := topFloorFormation(params["formation"])
	position, positionOK := topFloorInteger(params, "pos", true)
	if !formationOK || !positionOK || !onlyStockGameplayParams(params, "formation", "pos") {
		return app.PosRequest{}, false
	}
	return app.PosRequest{Formation: formation, Position: position}, true
}

func waveE14CResult(params map[string]any) (app.PosRequest, bool) {
	formation, formationOK := topFloorFormation(params["formation"])
	position, positionOK := topFloorInteger(params, "pos", true)
	damage, damageOK := waveE14CDamage(params["damage"])
	heroStatus, statusOK := params["hero_status"].(string)
	allowed := onlyStockGameplayParams(params, "damage", "formation", "hero_status", "pos")
	if !allowed || !formationOK || !positionOK || !damageOK || !statusOK {
		return app.PosRequest{}, false
	}
	return app.PosRequest{Formation: formation, Position: position, Damage: damage, HeroStatus: heroStatus}, true
}

func waveE14CDamage(raw any) (int64, bool) {
	if raw == nil {
		return 0, false
	}
	value, err := strconv.ParseFloat(fmt.Sprint(raw), 64)
	if err != nil || math.IsNaN(value) || math.IsInf(value, 0) || value < 0 {
		return 0, false
	}
	if value >= math.MaxInt64/2 {
		return math.MaxInt64 / 2, true
	}
	return int64(value), true
}

var waveE14CFailureRows = []failureRow{
	{match: d.ErrInvalid, class: failureMalformed, detail: "wave_e14c_invalid_parameter"},
	{match: d.ErrRefused, class: failureRefusal, code: unprovenRefusalCode},
	{match: appevents.ErrClaimMalformed, class: failureMalformed, detail: "wave_e14c_invalid_parameter"},
	{match: appevents.ErrClaimRejected, class: failureRefusal, code: unprovenRefusalCode},
	{match: economy.ErrInsufficientBalance, class: failureRefusal, balance: true},
	{match: appevents.ErrCatalogueMissing, class: failureUnavailable},
	{match: appevents.ErrUnavailable, class: failureUnavailable},
}
