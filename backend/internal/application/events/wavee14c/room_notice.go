package wavee14c

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	d "gxb.local/backend/v2/internal/domain/events/wavee14c"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const (
	// RoomNoticeRoute is the realtime wakeup route for Activity 1203 co-op rooms.
	RoomNoticeRoute = "wavee14c_room_notice"

	// RoomTypeRagnarok is xyd.RoomType.RAGNAROK (enums.lua:2687).
	RoomTypeRagnarok int64 = 4

	// Stock xyd.RagnarokFunctionType values (enums.lua:3243).
	FunctionRoomChange      int64 = 1
	FunctionEnterTeamFight  int64 = 2
	FunctionStartTeamFight  int64 = 3
	FunctionTeamFightResult int64 = 4
	FunctionFinishTeamFight int64 = 5
)

// RoomNoticeEmitter wakes gxb-realtime when a Ragnarok co-op room changes state.
type RoomNoticeEmitter interface {
	EmitRoomNotice(ctx context.Context, occurrenceID, roomID, functionType int64)
}

// RoomNotice is the canonical notice payload delivered via notice_type=32
// (ROOM_NOTICE, room_type=4) to every member of a Ragnarok co-op room.
type RoomNotice struct {
	RoomID       int64
	FunctionType int64
	Recipients   []identity.PlayerID
	Body         map[string]any
}

// FormatRoomNoticeRef encodes (occurrenceID, roomID, functionType) for wakeup transport.
func FormatRoomNoticeRef(occurrenceID, roomID, functionType int64) string {
	return fmt.Sprintf("%d:%d:%d", occurrenceID, roomID, functionType)
}

// ParseRoomNoticeRef decodes a wakeup reference produced by FormatRoomNoticeRef.
func ParseRoomNoticeRef(ref string) (occurrenceID, roomID, functionType int64, ok bool) {
	parts := strings.Split(ref, ":")
	if len(parts) != 3 {
		return 0, 0, 0, false
	}
	var err error
	if occurrenceID, err = strconv.ParseInt(parts[0], 10, 64); err != nil || occurrenceID <= 0 {
		return 0, 0, 0, false
	}
	if roomID, err = strconv.ParseInt(parts[1], 10, 64); err != nil || roomID <= 0 {
		return 0, 0, 0, false
	}
	if functionType, err = strconv.ParseInt(parts[2], 10, 64); err != nil || functionType < FunctionRoomChange || functionType > FunctionFinishTeamFight {
		return 0, 0, 0, false
	}
	return occurrenceID, roomID, functionType, true
}

// NoticeReader loads a Ragnarok co-op room for gxb-realtime push delivery.
type NoticeReader struct {
	Board    Board
	Profiles Profiles
	Queryer  tx.Queryer
}

// ReadRoomNotice builds the stock Ragnarok.lua:notice(arg_6_1) payload for ref.
func (r NoticeReader) ReadRoomNotice(ctx context.Context, ref string) (RoomNotice, bool, error) {
	occurrenceID, roomID, fnType, ok := ParseRoomNoticeRef(ref)
	if !ok || r.Board == nil || r.Queryer == nil {
		return RoomNotice{}, false, nil
	}
	record, err := r.Board.WaveE14CRoomTx(ctx, r.Queryer, occurrenceID, d.RoomPeriod, roomID)
	if err != nil || record == nil {
		return RoomNotice{}, false, err
	}
	var room d.Room
	if err := json.Unmarshal(record.Body, &room); err != nil {
		return RoomNotice{}, false, err
	}
	room = room.Normalize()
	recipients := make([]identity.PlayerID, 0, len(room.Members))
	for _, member := range room.Members {
		if member > 0 {
			recipients = append(recipients, identity.PlayerID(member))
		}
	}
	monsters := make([]any, 0, d.TeamMonsterCount)
	for i := 0; i < d.TeamMonsterCount; i++ {
		dmg := int64(0)
		if i < len(room.Damage) {
			dmg = room.Damage[i]
		}
		monsters = append(monsters, map[string]any{
			"monster_id": d.TeamMonsterIDs[i],
			"damage":     dmg,
			"is_dead":    flag(dmg >= d.BossKillDamage),
		})
	}
	posInfos := make([]any, 0, len(room.Positions))
	for _, pid := range room.Positions {
		posInfos = append(posInfos, pid)
	}
	roomInfo := map[string]any{
		"room_id":    room.RoomID,
		"owner":      room.Owner,
		"is_public":  room.IsPublic,
		"start_time": room.StartTime,
		"is_finish":  flag(room.Finished),
	}
	body := map[string]any{
		"room_type":     RoomTypeRagnarok,
		"function_type": fnType,
		"room_id":       room.RoomID,
		"room_info":     roomInfo,
		"monster_infos": monsters,
		"hero_infos":    []any{},
		"pos_infos":     posInfos,
	}
	return RoomNotice{
		RoomID:       room.RoomID,
		FunctionType: fnType,
		Recipients:   recipients,
		Body:         body,
	}, true, nil
}
