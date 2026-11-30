package stockruntime

import (
	"context"
	"fmt"

	app "gxb.local/backend/v2/internal/application/events/zhuge"
	rt "gxb.local/backend/v2/internal/application/realtimeauth"
	"gxb.local/backend/v2/internal/domain/economy"
	d "gxb.local/backend/v2/internal/domain/events/zhuge"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/protocol/httpedge"
)

// ZhugeMIDs are the event 1109 MIDs of I11A_EVENT_ZHUGE_V1. 2178, 2186, 2188,
// 2191, 2192, 2193, 2199 and 2200 are the L2 house economy; 2198 runs the L3
// server battle for result type 7 and the local transitions for the rest.
var ZhugeMIDs = []uint16{2176, 2177, 2178, 2179, 2180, 2181, 2182, 2183, 2184, 2185, 2186, 2187, 2188, 2189, 2190, 2191, 2192, 2193, 2194, 2195, 2196, 2197, 2198, 2199, 2200, 2201, 2202, 2203}

type ZhugePort interface {
	SelectTeam(context.Context, identity.ActorContext, app.TeamRequest, operation.Context) (map[string]any, error)
	SetExtraPartner(context.Context, identity.ActorContext, app.ExtraPartnerRequest, operation.Context) (map[string]any, error)
	ResetAdventure(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	StartAdventure(context.Context, identity.ActorContext, int64, operation.Context) (map[string]any, error)
	SelectDialog(context.Context, identity.ActorContext, int64, int64, int64, operation.Context) (map[string]any, error)
	EndDialog(context.Context, identity.ActorContext, app.EndDialogRequest, operation.Context) (map[string]any, error)
	Sweep(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	CompleteTask(context.Context, identity.ActorContext, int64, operation.Context) (map[string]any, error)
	Summon(context.Context, identity.ActorContext, app.SummonRequest, operation.Context) (map[string]any, error)
	FightBoss(context.Context, identity.ActorContext, app.BossRequest, operation.Context) (map[string]any, error)
	ExchangeBook(context.Context, identity.ActorContext, app.ExchangeRequest, operation.Context) (map[string]any, error)
	BuyShopItem(context.Context, identity.ActorContext, app.ShopRequest, operation.Context) (map[string]any, error)
	UseItem(context.Context, identity.ActorContext, app.UseItemRequest, operation.Context) (map[string]any, error)
	AdventureLog(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	RecoverEnergy(context.Context, identity.ActorContext, app.RecoverRequest, operation.Context) (map[string]any, error)
	Spy(context.Context, identity.ActorContext, int64, operation.Context) (map[string]any, error)
	Skip(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	RandomTask(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	SelectTask(context.Context, identity.ActorContext, int64, operation.Context) (map[string]any, error)
	NoteInfo(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	ChangeSummonType(context.Context, identity.ActorContext, int64, operation.Context) (map[string]any, error)
	LegacyBase(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	LegacyBoss(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	LegacyRank(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
}

type ZhugeDispatcher struct {
	Authority rt.GameplayAuthorityPort
	Service   ZhugePort
}

func (o ZhugeDispatcher) Dispatch(ctx context.Context, req httpedge.DispatchRequest) httpedge.Response {
	a, fail := (HeroDispatcher{Authority: o.Authority}).actor(ctx, req)
	if fail != nil {
		return *fail
	}
	if o.Service == nil {
		return failureReply(defect(nil))
	}
	p, op := req.Envelope.Params, req.Envelope.Operation
	bad := failureReply(malformed("zhuge_invalid_parameter"))
	var body map[string]any
	var err error
	switch req.Envelope.MID {
	case 2176:
		partners, okPartners := zhugePipe(p["partner_ids"])
		rentPartners, okRentPartners := zhugePipe(p["rent_partner_ids"])
		pets, okPets := zhugePipe(p["pet_ids"])
		rentPets, okRentPets := zhugePipe(p["rent_pet_ids"])
		if !okPartners || !okRentPartners || !okPets || !okRentPets || !onlyStockGameplayParams(p, "partner_ids", "rent_partner_ids", "pet_ids", "rent_pet_ids") {
			return bad
		}
		body, err = o.Service.SelectTeam(ctx, a, app.TeamRequest{PartnerIDs: partners, RentPartnerIDs: rentPartners, PetIDs: pets, RentPetIDs: rentPets}, op)
	case 2177:
		partners, okPartners := zhugePipe(p["partner_ids"])
		rentPartners, okRentPartners := zhugePipe(p["rent_partner_ids"])
		if !okPartners || !okRentPartners || !onlyStockGameplayParams(p, "partner_ids", "rent_partner_ids") {
			return bad
		}
		body, err = o.Service.SetExtraPartner(ctx, a, app.ExtraPartnerRequest{PartnerIDs: partners, RentPartnerIDs: rentPartners}, op)
	case 2179, 2195:
		if !onlyStockGameplayParams(p) {
			return bad
		}
		body, err = o.Service.LegacyBase(ctx, a, op)
	case 2180, 2189, 2190:
		// No live caller; the old tables are gone (ZR §6).
		return failZhuge(fmt.Errorf("%w: legacy MID %d", d.ErrRefused, req.Envelope.MID))
	case 2181:
		index, ok := topFloorInteger(p, "index", true)
		if !ok || !onlyStockGameplayParams(p, "index") {
			return bad
		}
		body, err = o.Service.StartAdventure(ctx, a, index, op)
	case 2182:
		if !onlyStockGameplayParams(p) {
			return bad
		}
		body, err = o.Service.ResetAdventure(ctx, a, op)
	case 2183:
		if !onlyStockGameplayParams(p) {
			return bad
		}
		body, err = o.Service.NoteInfo(ctx, a, op)
	case 2184:
		if !onlyStockGameplayParams(p) {
			return bad
		}
		body, err = o.Service.RandomTask(ctx, a, op)
	case 2185:
		selected, ok := topFloorInteger(p, "cur_select", true)
		if !ok || !onlyStockGameplayParams(p, "cur_select") {
			return bad
		}
		body, err = o.Service.SelectTask(ctx, a, selected, op)
	case 2187:
		if !onlyStockGameplayParams(p) {
			return bad
		}
		body, err = o.Service.LegacyRank(ctx, a, op)
	case 2194:
		if !onlyStockGameplayParams(p) {
			return bad
		}
		body, err = o.Service.LegacyBoss(ctx, a, op)
	case 2178:
		if !onlyStockGameplayParams(p) {
			return bad
		}
		body, err = o.Service.Sweep(ctx, a, op)
	case 2186:
		isWin, ok := topFloorInteger(p, "is_win", true)
		if !ok || !onlyStockGameplayParams(p, "is_win") {
			return bad
		}
		body, err = o.Service.CompleteTask(ctx, a, isWin, op)
	case 2188:
		summonType, okType := topFloorInteger(p, "summon_type", true)
		summonIndex, okIndex := topFloorInteger(p, "summon_index", true)
		if !okType || !okIndex || !onlyStockGameplayParams(p, "summon_type", "summon_index") {
			return bad
		}
		body, err = o.Service.Summon(ctx, a, app.SummonRequest{SummonType: summonType, SummonIndex: summonIndex}, op)
	case 2191:
		itemIDs, okItems := zhugePipe(p["item_ids"])
		if !okItems || len(itemIDs) != 1 || !onlyStockGameplayParams(p, "item_ids") {
			return bad
		}
		body, err = o.Service.BuyShopItem(ctx, a, app.ShopRequest{ItemID: itemIDs[0]}, op)
	case 2192:
		itemID, okItem := topFloorInteger(p, "item_id", true)
		partnerID, okPartner := topFloorInteger(p, "partner_id", true)
		if !okItem || !okPartner || !onlyStockGameplayParams(p, "item_id", "partner_id") {
			return bad
		}
		body, err = o.Service.UseItem(ctx, a, app.UseItemRequest{ItemID: itemID, PartnerID: partnerID}, op)
	case 2193:
		damage, okDamage := topFloorInteger(p, "damage", true)
		if !okDamage || !onlyStockGameplayParams(p, "damage") {
			return bad
		}
		body, err = o.Service.FightBoss(ctx, a, app.BossRequest{Damage: damage}, op)
	case 2199:
		id, okID := topFloorInteger(p, "id", true)
		if !okID || !onlyStockGameplayParams(p, "id") {
			return bad
		}
		body, err = o.Service.ExchangeBook(ctx, a, app.ExchangeRequest{ID: id}, op)
	case 2200:
		if !onlyStockGameplayParams(p) {
			return bad
		}
		body, err = o.Service.AdventureLog(ctx, a, op)
	case 2196:
		kind, okKind := topFloorInteger(p, "recover_type", true)
		num, okNum := topFloorInteger(p, "num", true)
		if !okKind || !okNum || !onlyStockGameplayParams(p, "recover_type", "num") {
			return bad
		}
		body, err = o.Service.RecoverEnergy(ctx, a, app.RecoverRequest{RecoverType: kind, Num: num}, op)
	case 2197:
		index, okIndex := topFloorInteger(p, "index", true)
		eventID, okEvent := topFloorInteger(p, "event_id", true)
		dialogID, okDialog := topFloorInteger(p, "dialog_id", true)
		if !okIndex || !okEvent || !okDialog || !onlyStockGameplayParams(p, "index", "event_id", "dialog_id") {
			return bad
		}
		body, err = o.Service.SelectDialog(ctx, a, eventID, dialogID, index, op)
	case 2198:
		index, okIndex := topFloorInteger(p, "index", true)
		eventID, okEvent := topFloorInteger(p, "event_id", true)
		dialogID, okDialog := topFloorInteger(p, "dialog_id", true)
		if !okIndex || !okEvent || !okDialog || !onlyStockGameplayParams(p, "index", "event_id", "dialog_id", "params") {
			return bad
		}
		params, okParams := zhugeEndDialogParams(p["params"])
		if !okParams {
			return bad
		}
		body, err = o.Service.EndDialog(ctx, a, app.EndDialogRequest{EventID: eventID, DialogID: dialogID, Index: index, Params: params}, op)
	case 2201:
		goal, ok := topFloorInteger(p, "goal_energy", true)
		if !ok || !onlyStockGameplayParams(p, "goal_energy") {
			return bad
		}
		body, err = o.Service.Spy(ctx, a, goal, op)
	case 2202:
		summonType, ok := topFloorInteger(p, "summon_type", true)
		if !ok || !onlyStockGameplayParams(p, "summon_type") {
			return bad
		}
		body, err = o.Service.ChangeSummonType(ctx, a, summonType, op)
	case 2203:
		if !onlyStockGameplayParams(p) {
			return bad
		}
		body, err = o.Service.Skip(ctx, a, op)
	default:
		return bad
	}
	if err != nil {
		return failZhuge(err)
	}
	if body == nil {
		body = map[string]any{}
	}
	return okI5(body)
}

// zhugePipe reads one pipe string parameter; absent and empty are no ids.
func zhugePipe(raw any) ([]int64, bool) {
	if raw == nil {
		return []int64{}, true
	}
	text, ok := raw.(string)
	if !ok {
		return nil, false
	}
	ids, err := d.ParsePipeIDs(text)
	return ids, err == nil
}

// zhugeEndDialogParams reads the 2198 params object. The client sends exactly
// one variant per result type; unknown keys refuse rather than being ignored.
func zhugeEndDialogParams(raw any) (d.EndDialogParams, bool) {
	if raw == nil {
		return d.EndDialogParams{}, true
	}
	object, ok := raw.(map[string]any)
	if !ok {
		return d.EndDialogParams{}, false
	}
	out := d.EndDialogParams{}
	for key, value := range object {
		switch key {
		case "partner_id":
			number, ok := topFloorInteger(object, key, true)
			if !ok {
				return d.EndDialogParams{}, false
			}
			out.PartnerID = number
		case "open_index":
			number, ok := topFloorInteger(object, key, true)
			if !ok {
				return d.EndDialogParams{}, false
			}
			out.OpenIndex = number
		case "pet_id":
			number, ok := topFloorInteger(object, key, true)
			if !ok {
				return d.EndDialogParams{}, false
			}
			out.PetID = number
		case "team_str":
			text, ok := value.(string)
			if !ok {
				return d.EndDialogParams{}, false
			}
			team, err := d.ParsePipeIDs(text)
			if err != nil {
				return d.EndDialogParams{}, false
			}
			out.Team = team
		default:
			return d.EndDialogParams{}, false
		}
	}
	return out, true
}

var zhugeFailureRows = []failureRow{
	{match: economy.ErrInsufficientBalance, class: failureRefusal, balance: true},
	{match: d.ErrInvalid, class: failureMalformed, detail: "zhuge_invalid_parameter"},
	{match: d.ErrRefused, class: failureRefusal, code: unprovenRefusalCode},
}

func failZhuge(err error) httpedge.Response {
	return failureFromRows(zhugeFailureRows, err)
}
