package stockruntime

import (
	"context"

	rt "gxb.local/backend/v2/internal/application/realtimeauth"
	app "gxb.local/backend/v2/internal/application/skinshop"
	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/identity"
	d "gxb.local/backend/v2/internal/domain/skinshop"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/protocol/httpedge"
)

// Skin shop stock MIDs (src_64 mid.lua): 2980 SKIN_SHOP_INFO, 2981
// SKIN_SHOP_BUY. The stock client's 2980 callback ignores the body; the OTA
// patch reads it. Both are registered before InactiveModeDispatcher.
var SkinShopMIDs = []uint16{2980, 2981}

// SkinShopPort is the skin-shop command owner.
type SkinShopPort interface {
	Info(context.Context, identity.ActorContext, operation.Context) (app.InfoReply, error)
	Buy(context.Context, identity.ActorContext, int64, int64, operation.Context) (map[string]any, error)
}

type SkinShopDispatcher struct {
	Authority rt.GameplayAuthorityPort
	Service   SkinShopPort
}

func (s SkinShopDispatcher) Dispatch(ctx context.Context, req httpedge.DispatchRequest) httpedge.Response {
	a, fail := (HeroDispatcher{Authority: s.Authority}).actor(ctx, req)
	if fail != nil {
		return *fail
	}
	if s.Service == nil {
		return failureReply(defect(nil))
	}
	p, op := req.Envelope.Params, req.Envelope.Operation
	switch req.Envelope.MID {
	case 2980:
		if !onlyStockGameplayParams(p) {
			return badHero("invalid_skin_shop_info")
		}
		info, err := s.Service.Info(ctx, a, op)
		if err != nil {
			return failSkinShop(err)
		}
		return okI5(info.Body())
	case 2981:
		id, idErr := requiredInt64(p, "id")
		subType, subTypeErr := requiredInt64(p, "sub_type")
		if !onlyStockGameplayParams(p, "id", "sub_type") || idErr != nil || subTypeErr != nil || id <= 0 || subType <= 0 {
			return badHero("invalid_skin_shop_buy")
		}
		body, err := s.Service.Buy(ctx, a, id, subType, op)
		if err != nil {
			return failSkinShop(err)
		}
		return okI5(body)
	}
	return badHero("unsupported_skin_shop_mid")
}

// Stock message 35035 is "you have this skin and can't use skin experience
// card"; it is the closest client row for an already-owned skin and is the
// MID 60 precedent (hero_dispatcher.go:205-207).
const skinShopAlreadyOwnedCode int64 = 35035

var skinShopFailureRows = []failureRow{
	{match: d.ErrAlreadyOwned, class: failureRefusal, code: skinShopAlreadyOwnedCode},
	{match: d.ErrRefused, class: failureRefusal, code: unprovenRefusalCode},
	{match: d.ErrInvalid, class: failureMalformed, detail: "invalid_skin_shop_request"},
	{match: d.ErrOverlayInvalid, class: failureDefect},
	{match: d.ErrUnavailable, class: failureUnavailable},
	{match: economy.ErrInsufficientBalance, class: failureRefusal, balance: true},
}

func failSkinShop(err error) httpedge.Response {
	return failureFromRows(skinShopFailureRows, err)
}
