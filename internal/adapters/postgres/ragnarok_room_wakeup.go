//go:build postgres

package postgres

import (
	"context"
	"fmt"
	"time"

	wake "gxb.local/backend/v2/internal/application/realtimewakeup"
)

const ragnarokRoomNoticeRoute = "wavee14c_room_notice"

// RagnarokRoomWakeupEmitter notifies gxb-realtime when an Activity 1203 co-op
// room updates so online members receive ROOM_NOTICE (notice_type=32, room_type=4).
type RagnarokRoomWakeupEmitter struct {
	Pool    *Pool
	OnError func(error)
}

func (e RagnarokRoomWakeupEmitter) EmitRoomNotice(ctx context.Context, occurrenceID, roomID, functionType int64) {
	if e.Pool == nil || occurrenceID <= 0 || roomID <= 0 {
		return
	}
	ref := fmt.Sprintf("%d:%d:%d", occurrenceID, roomID, functionType)
	bounded, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	if err := EmitRealtimeWakeup(bounded, socialWakeupExecer{e.Pool}, wake.Envelope{
		Version: 1,
		Route:   ragnarokRoomNoticeRoute,
		Ref:     ref,
	}); err != nil && e.OnError != nil {
		e.OnError(err)
	}
}
