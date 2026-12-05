package stockruntime

import (
	"context"

	appevents "gxb.local/backend/v2/internal/application/events"
	app "gxb.local/backend/v2/internal/application/events/secretshop"
	rt "gxb.local/backend/v2/internal/application/realtimeauth"
	"gxb.local/backend/v2/internal/domain/economy"
	d "gxb.local/backend/v2/internal/domain/events/secretshop"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/protocol/httpedge"
)

const (
	// DiscountShopBuyMID is MID 2752 DISCOUNT_SHOP_BUY (event 1180).
	DiscountShopBuyMID uint16 = 2752
	// DiscountShopRefreshMID is MID 2753 DISCOUNT_SHOP_REFRESH (event 1180).
	DiscountShopRefreshMID uint16 = 2753
	// DiscountShopTaskMID is MID 2759 DISCOUNT_SHOP_GET_TASK (event 1180).
	DiscountShopTaskMID uint16 = 2759
)

// SecretShopMIDs are the event 1180 wire surfaces this dispatcher serves
// (I11A_EVENTS_WAVE_E5_V1 section 1.2).
var SecretShopMIDs = []uint16{DiscountShopBuyMID, DiscountShopRefreshMID, DiscountShopTaskMID}

// SecretShopPort is the event 1180 command surface.
type SecretShopPort interface {
	Buy(context.Context, identity.ActorContext, app.BuyRequest, operation.Context) (map[string]any, error)
	Refresh(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	ClaimMission(context.Context, identity.ActorContext, int64, operation.Context) (map[string]any, error)
}

// SecretShopDispatcher serves MID 2752, 2753 and 2759.
type SecretShopDispatcher struct {
	Authority rt.GameplayAuthorityPort
	Service   SecretShopPort
}

func (o SecretShopDispatcher) Dispatch(ctx context.Context, req httpedge.DispatchRequest) httpedge.Response {
	a, fail := (HeroDispatcher{Authority: o.Authority}).actor(ctx, req)
	if fail != nil {
		return *fail
	}
	p := req.Envelope.Params
	bad := failureReply(malformed("secretshop_invalid_parameter"))
	var body map[string]any
	var err error
	switch req.Envelope.MID {
	case DiscountShopBuyMID:
		slotID, okSlot := topFloorInteger(p, "id", true)
		cost, okCost := topFloorInteger(p, "cost", true)
		itemID, okItem := topFloorInteger(p, "item_id", true)
		useItem, okUse := topFloorInteger(p, "use_item", false)
		if !okSlot || !okCost || !okItem || !okUse || o.Service == nil || !onlyStockGameplayParams(p, "id", "cost", "item_id", "use_item") {
			return bad
		}
		body, err = o.Service.Buy(ctx, a, app.BuyRequest{SlotID: slotID, Cost: cost, ItemID: itemID, UseItem: useItem}, req.Envelope.Operation)
	case DiscountShopRefreshMID:
		if o.Service == nil || !onlyStockGameplayParams(p) {
			return bad
		}
		body, err = o.Service.Refresh(ctx, a, req.Envelope.Operation)
	case DiscountShopTaskMID:
		missionID, ok := topFloorInteger(p, "mission_id", true)
		if !ok || o.Service == nil || !onlyStockGameplayParams(p, "mission_id") {
			return bad
		}
		body, err = o.Service.ClaimMission(ctx, a, missionID, req.Envelope.Operation)
	default:
		return bad
	}
	if err != nil {
		return failSecretShop(err)
	}
	if body == nil {
		body = map[string]any{}
	}
	return okI5(body)
}

var secretShopFailureRows = []failureRow{
	{match: d.ErrInvalid, class: failureMalformed, detail: "secretshop_invalid_parameter"},
	{match: d.ErrRefused, class: failureRefusal, code: unprovenRefusalCode},
	{match: appevents.ErrClaimMalformed, class: failureMalformed, detail: "secretshop_invalid_parameter"},
	{match: appevents.ErrClaimRejected, class: failureRefusal, code: unprovenRefusalCode},
	{match: economy.ErrInsufficientBalance, class: failureRefusal, balance: true},
	{match: appevents.ErrCatalogueMissing, class: failureUnavailable},
	{match: appevents.ErrUnavailable, class: failureUnavailable},
}

func failSecretShop(err error) httpedge.Response {
	return failureFromRows(secretShopFailureRows, err)
}
