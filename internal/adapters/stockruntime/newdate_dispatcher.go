package stockruntime

import (
	"context"

	appevents "gxb.local/backend/v2/internal/application/events"
	app "gxb.local/backend/v2/internal/application/events/newdate"
	rt "gxb.local/backend/v2/internal/application/realtimeauth"
	"gxb.local/backend/v2/internal/domain/economy"
	d "gxb.local/backend/v2/internal/domain/events/newdate"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/eventnewdate"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/protocol/httpedge"
)

const (
	// SelectDateHeroMID is MID 2065 SELECT_DATE_HERO (event 1107).
	SelectDateHeroMID uint16 = 2065
	// ChangeDateHeroMID is MID 2066 CHANGE_DATE_HERO (event 1107).
	ChangeDateHeroMID uint16 = 2066
	// SelectDateHero2MID is MID 2067 SELECT_DATE_HERO_2 (event 1126).
	SelectDateHero2MID uint16 = 2067
)

// NewDateMIDs are the event 1107/1126 wire surfaces this dispatcher serves
// (I11A_EVENTS_WAVE_E1_V1 section 2.3).
var NewDateMIDs = []uint16{SelectDateHeroMID, ChangeDateHeroMID, SelectDateHero2MID}

// NewDatePort is the partner-selection command surface of one dating child.
type NewDatePort interface {
	SelectHero(context.Context, identity.ActorContext, app.SelectHeroRequest, operation.Context) (map[string]any, error)
	ChangeHero(context.Context, identity.ActorContext, int64, operation.Context) (map[string]any, error)
}

// NewDateDispatcher serves SELECT_DATE_HERO, CHANGE_DATE_HERO and
// SELECT_DATE_HERO_2 for the two dating activities.
type NewDateDispatcher struct {
	Authority rt.GameplayAuthorityPort
	Service   NewDatePort
	Second    NewDatePort
}

func (o NewDateDispatcher) Dispatch(ctx context.Context, req httpedge.DispatchRequest) httpedge.Response {
	a, fail := (HeroDispatcher{Authority: o.Authority}).actor(ctx, req)
	if fail != nil {
		return *fail
	}
	p := req.Envelope.Params
	bad := failureReply(malformed("newdate_invalid_parameter"))
	var body map[string]any
	var err error
	switch req.Envelope.MID {
	case SelectDateHeroMID:
		heroID, ok := topFloorInteger(p, "hero_id", true)
		if !ok || o.Service == nil || !onlyStockGameplayParams(p, "hero_id") {
			return bad
		}
		body, err = o.Service.SelectHero(ctx, a, app.SelectHeroRequest{ActivityID: eventnewdate.FirstActivityID, HeroID: heroID}, req.Envelope.Operation)
	case SelectDateHero2MID:
		heroID, ok := topFloorInteger(p, "hero_id", true)
		if !ok || o.Second == nil || !onlyStockGameplayParams(p, "hero_id") {
			return bad
		}
		body, err = o.Second.SelectHero(ctx, a, app.SelectHeroRequest{ActivityID: eventnewdate.SecondActivityID, HeroID: heroID}, req.Envelope.Operation)
	case ChangeDateHeroMID:
		if o.Service == nil || !onlyStockGameplayParams(p) {
			return bad
		}
		body, err = o.Service.ChangeHero(ctx, a, eventnewdate.FirstActivityID, req.Envelope.Operation)
	default:
		return bad
	}
	if err != nil {
		return failNewDate(err)
	}
	if body == nil {
		body = map[string]any{}
	}
	return okI5(body)
}

var newDateFailureRows = []failureRow{
	{match: d.ErrInvalid, class: failureMalformed, detail: "newdate_invalid_parameter"},
	{match: appevents.ErrClaimMalformed, class: failureMalformed, detail: "newdate_invalid_parameter"},
	{match: appevents.ErrClaimRejected, class: failureRefusal, code: unprovenRefusalCode},
	{match: economy.ErrInsufficientBalance, class: failureRefusal, balance: true},
	{match: appevents.ErrUnavailable, class: failureUnavailable},
}

func failNewDate(err error) httpedge.Response {
	return failureFromRows(newDateFailureRows, err)
}
