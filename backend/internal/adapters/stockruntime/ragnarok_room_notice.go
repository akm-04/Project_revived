package stockruntime

import (
	"context"
	"errors"

	app "gxb.local/backend/v2/internal/application/events/wavee14c"
	"gxb.local/backend/v2/internal/protocol/amf3"
	"gxb.local/backend/v2/internal/protocol/mids"
	rt "gxb.local/backend/v2/internal/protocol/realtime"
)

// RagnarokRoomNoticeType is the stock ROOM_NOTICE (32); room_type 4 routes
// SelfPlayer:handleRoomNotice to Ragnarok:notice.
const RagnarokRoomNoticeType int64 = 32

// RagnarokRoomNoticeSource loads one Ragnarok room notice by wakeup ref.
type RagnarokRoomNoticeSource interface {
	ReadRoomNotice(context.Context, string) (app.RoomNotice, bool, error)
}

// NewRagnarokRoomNoticeRegistry registers MIDPlayerNotice / notice_type 32 for
// Activity 1203 (Ragnarok) co-op rooms.
func NewRagnarokRoomNoticeRegistry() (rt.EventRegistry, error) {
	return rt.NewEventRegistry(
		nil,
		[]rt.NoticeRegistration{
			{
				ParentMID:  mids.MIDPlayerNotice,
				Namespace:  rt.NoticeNamespaceGeneric,
				NoticeType: RagnarokRoomNoticeType,
				Roles:      []rt.Role{rt.World},
				Validate:   ValidateRagnarokRoomNotice,
			},
		},
	)
}

// ValidateRagnarokRoomNotice enforces room_type == 4 and function_type in 1..5.
func ValidateRagnarokRoomNotice(value any) error {
	body, ok := noticeParams(value)
	if !ok {
		return rt.ErrInvalidS2CPayload
	}
	fn, fnOK := body["function_type"].(int64)
	roomType, rtOK := body["room_type"].(int64)
	if !fnOK || fn < app.FunctionRoomChange || fn > app.FunctionFinishTeamFight || !rtOK || roomType != app.RoomTypeRagnarok {
		return rt.ErrInvalidS2CPayload
	}
	return nil
}

// RagnarokRoomNoticeHandler pushes Ragnarok co-op room notices when woken.
type RagnarokRoomNoticeHandler struct {
	Service  RagnarokRoomNoticeSource
	Delivery RoomDelivery
}

// ReloadAndDeliver reads the room notice and publishes it to all online members.
func (h RagnarokRoomNoticeHandler) ReloadAndDeliver(ctx context.Context, reference string) error {
	if h.Service == nil {
		return errors.New("ragnarok room notice source unavailable")
	}
	view, found, err := h.Service.ReadRoomNotice(ctx, reference)
	if err != nil || !found || len(view.Recipients) == 0 {
		return err
	}
	converted, err := amfFromValue(view.Body)
	if err != nil {
		return err
	}
	frame := &amf3.Object{Properties: []amf3.Property{
		{Name: "notice_type", Value: RagnarokRoomNoticeType},
		{Name: "params", Value: converted},
	}}
	for _, player := range view.Recipients {
		if err := h.Delivery.Deliver(ctx, player, mids.MIDPlayerNotice, frame); err != nil {
			return err
		}
	}
	return nil
}
