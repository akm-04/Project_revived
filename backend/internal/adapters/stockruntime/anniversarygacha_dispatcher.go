package stockruntime

import (
	"context"

	appevents "gxb.local/backend/v2/internal/application/events"
	app "gxb.local/backend/v2/internal/application/events/anniversarygacha"
	rt "gxb.local/backend/v2/internal/application/realtimeauth"
	"gxb.local/backend/v2/internal/domain/economy"
	d "gxb.local/backend/v2/internal/domain/events/anniversarygacha"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/protocol/httpedge"
)

// AnniversaryGachaMIDs are the event 1187 wire surfaces this dispatcher
// serves: MID 3107 ACTIVITY_1187_AWARD (I11A_EVENTS_WAVE_E7B_V1 section 1).
var AnniversaryGachaMIDs = []uint16{3107}

// AnniversaryGachaPort is event 1187's guarantee-gift command.
type AnniversaryGachaPort interface {
	ClaimGift(context.Context, identity.ActorContext, app.GiftRequest, operation.Context) (map[string]any, error)
}

// AnniversaryGachaDispatcher serves the MID 3107 guarantee claim.
type AnniversaryGachaDispatcher struct {
	Authority rt.GameplayAuthorityPort
	Service   AnniversaryGachaPort
}

func (o AnniversaryGachaDispatcher) Dispatch(ctx context.Context, req httpedge.DispatchRequest) httpedge.Response {
	a, fail := (HeroDispatcher{Authority: o.Authority}).actor(ctx, req)
	if fail != nil {
		return *fail
	}
	if o.Service == nil {
		return failureReply(defect(nil))
	}
	p := req.Envelope.Params
	activityID, activityOK := topFloorInteger(p, "activity_id", true)
	awardID, awardOK := topFloorInteger(p, "award_id", true)
	if !activityOK || !awardOK || !onlyStockGameplayParams(p, "activity_id", "award_id") {
		return failureReply(malformed("anniversarygacha_invalid_parameter"))
	}
	body, err := o.Service.ClaimGift(ctx, a, app.GiftRequest{ActivityID: activityID, AwardID: awardID}, req.Envelope.Operation)
	if err != nil {
		return failAnniversaryGacha(err)
	}
	if body == nil {
		body = map[string]any{}
	}
	return okI5(body)
}

var anniversaryGachaFailureRows = []failureRow{
	{match: d.ErrInvalid, class: failureMalformed, detail: "anniversarygacha_invalid_parameter"},
	{match: appevents.ErrClaimMalformed, class: failureMalformed, detail: "anniversarygacha_invalid_parameter"},
	{match: appevents.ErrClaimRejected, class: failureRefusal, code: unprovenRefusalCode},
	{match: economy.ErrInsufficientBalance, class: failureRefusal, balance: true},
	{match: appevents.ErrUnavailable, class: failureUnavailable},
}

func failAnniversaryGacha(err error) httpedge.Response {
	return failureFromRows(anniversaryGachaFailureRows, err)
}
