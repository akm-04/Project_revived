package stockruntime

import (
	"context"

	rt "gxb.local/backend/v2/internal/application/realtimeauth"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/protocol/httpedge"
)

// HeroSellAwardMIDs is the I10 paid-offer command. It is separate from the
// items-energy family because it debits a pack the client chose a gift from.
var HeroSellAwardMIDs = []uint16{1051}

type HeroSellAwardPort interface {
	HeroSellAward(context.Context, identity.ActorContext, int64, operation.Context) (map[string]any, error)
}

type HeroSellAwardDispatcher struct {
	Authority rt.GameplayAuthorityPort
	Service   HeroSellAwardPort
}

func (o HeroSellAwardDispatcher) Dispatch(ctx context.Context, req httpedge.DispatchRequest) httpedge.Response {
	a, fail := (HeroDispatcher{Authority: o.Authority}).actor(ctx, req)
	if fail != nil {
		return *fail
	}
	if o.Service == nil {
		return failureReply(defect(nil))
	}
	if req.Envelope.MID != 1051 {
		return failureReply(refusal(unprovenRefusalCode))
	}
	p, op := req.Envelope.Params, req.Envelope.Operation
	giftID, ok := topFloorInteger(p, "gift_id", true)
	if !ok || giftID <= 0 || !onlyStockGameplayParams(p, "gift_id") {
		return itemsEnergyMalformed()
	}
	body, err := o.Service.HeroSellAward(ctx, a, giftID, op)
	return itemsEnergyReply(body, err)
}
