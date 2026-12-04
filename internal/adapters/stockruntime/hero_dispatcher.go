package stockruntime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	apphero "gxb.local/backend/v2/internal/application/characterhero"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	apprealtime "gxb.local/backend/v2/internal/application/realtimeauth"
	"gxb.local/backend/v2/internal/domain/character"
	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/changes"
	"gxb.local/backend/v2/internal/foundation/operation"
	heroproj "gxb.local/backend/v2/internal/projection/hero"
	"gxb.local/backend/v2/internal/protocol/httpedge"
)

type HeroServicePort interface {
	RosterView(context.Context, identity.ActorContext, time.Time) (character.HeroRoot, []apphero.HeroRosterView, error)
	SaveSortType(context.Context, identity.ActorContext, int64, operation.Context) error
	SaveBackpackSortType(context.Context, identity.ActorContext, int64, operation.Context) error
	UseExpItem(context.Context, identity.ActorContext, int64, int64, int64, operation.Context) (apphero.ExpResult, error)
	UseExpItems(context.Context, identity.ActorContext, int64, []appi5.HeroExpItemDebit, operation.Context) (apphero.ExpResult, error)
	EquipItem(context.Context, identity.ActorContext, int64, int64, operation.Context) (apphero.EquipItemResult, error)
	OneKeyEquip(context.Context, identity.ActorContext, int64, operation.Context) (apphero.OneKeyEquipResult, error)
	EnhanceSuperEquipment(context.Context, identity.ActorContext, int64, int64, int64, operation.Context) (apphero.EnhanceSuperEquipmentResult, error)
	FeedFumo(context.Context, identity.ActorContext, int64, int64, []int64, operation.Context) (apphero.FumoResult, error)
	PowerUpHero(context.Context, identity.ActorContext, int64, operation.Context) (apphero.HeroPromotionResult, error)
	OneClickJinjie(context.Context, identity.ActorContext, int64, operation.Context) (apphero.HeroPromotionResult, error)
	Evolve(context.Context, identity.ActorContext, int64, operation.Context) error
	HeroPieces(context.Context, identity.ActorContext, operation.Context) (map[int64]int64, error)
	SummonNormal(context.Context, identity.ActorContext, int64, int64, int64, operation.Context) (character.Hero, error)
	CreateVows(context.Context, identity.ActorContext, int64, operation.Context) (character.Hero, error)
}

type HeroEconomyProjectionPort interface {
	CurrentScalar(context.Context, identity.PlayerID, string, operation.Context) (int64, error)
}

type HeroAppearanceServicePort interface {
	SkinOn(context.Context, identity.ActorContext, int64, int64, operation.Context) (apphero.SkinOnResult, error)
	SkinCancel(context.Context, identity.ActorContext, int64, operation.Context) (apphero.SkinCancelResult, error)
	UseIllusionSkinItem(context.Context, identity.ActorContext, int64, int64, operation.Context) (apphero.IllusionSelectResult, error)
}

type HeroLIVEAppearanceServicePort interface {
	UnlockLIVE(context.Context, identity.ActorContext, int64, int64, operation.Context) (apphero.LIVEUnlockResult, error)
	SetLIVEShow(context.Context, identity.ActorContext, int64, int64, bool, operation.Context) (apphero.LIVEShowResult, error)
}

type HeroBookmarkServicePort interface {
	SetBookmark(context.Context, identity.ActorContext, int64, int64, operation.Context) (apphero.BookmarkResult, error)
}

type HeroSkillChoicePort interface {
	ChangeSkill(context.Context, identity.ActorContext, int64, int64, int64, operation.Context) (apphero.SkillChoiceResult, error)
}

type HeroSkillLevelPort interface {
	SetSkillLevel(context.Context, identity.ActorContext, int64, int64, operation.Context) (apphero.HeroSkillLevelResult, error)
	SetAllSkillLevels(context.Context, identity.ActorContext, int64, []apphero.HeroSkillLevelChange, operation.Context) (apphero.HeroSkillLevelResult, error)
	SkillLevelView(context.Context, identity.ActorContext, int64, operation.Context) (apphero.HeroSkillLevelView, error)
}
type HeroRosterBodyPort interface {
	Read(context.Context, identity.ActorContext, operation.Context, uint16, int64) (map[string]any, error)
}
type HeroDispatcher struct {
	Roster      HeroRosterBodyPort
	Skills      HeroSkillChoicePort
	SkillLevels HeroSkillLevelPort
	Bookmark    HeroBookmarkServicePort
	Authority   apprealtime.GameplayAuthorityPort
	Service     HeroServicePort
	Appearance  HeroAppearanceServicePort
	LIVE        HeroLIVEAppearanceServicePort
	Economy     HeroEconomyProjectionPort
}

func (d HeroDispatcher) Dispatch(ctx context.Context, req httpedge.DispatchRequest) httpedge.Response {
	actor, fail := d.actor(ctx, req)
	if fail != nil {
		return *fail
	}
	if d.Service == nil {
		return failureReply(defect(nil))
	}
	switch req.Envelope.MID {
	case 53:
		if d.SkillLevels == nil {
			return failureReply(defect(nil))
		}
		if !onlyStockGameplayParams(req.Envelope.Params, "partner_id", "skill_index") {
			return badHero("invalid_hero_skill_level")
		}
		partner, partnerErr := requiredInt64(req.Envelope.Params, "partner_id")
		slot, slotErr := requiredInt64(req.Envelope.Params, "skill_index")
		if partnerErr != nil || slotErr != nil || partner <= 0 || slot < 1 || slot > 6 {
			return badHero("invalid_hero_skill_level")
		}
		result, err := d.SkillLevels.SetSkillLevel(ctx, actor, partner, slot, req.Envelope.Operation)
		if err != nil {
			var refused apphero.HeroSkillLevelRefusalError
			if errors.As(err, &refused) {
				return failureReply(refusalWithBody(heroSkillLevelRefusalCode(refused.Reason), map[string]any{"skill_point": refused.SkillPoint, "skill_time": refused.SkillTime}))
			}
			return failHeroSkillLevel(err)
		}
		body := map[string]any{"skill_point": result.SkillPoint, "skill_time": result.SkillTime}
		if !result.Success {
			return failureReply(refusalWithBody(heroSkillLevelRefusalCode(result.RefusalReason), body))
		}
		return httpedge.Response{HTTPStatus: http.StatusOK, Body: body}
	case 39:
		if d.SkillLevels == nil {
			return failureReply(defect(nil))
		}
		if !onlyStockGameplayParams(req.Envelope.Params, "partner_id", "skill_colors", "skill_counts") {
			return badHero("invalid_hero_skill_levels")
		}
		partner, partnerErr := requiredInt64(req.Envelope.Params, "partner_id")
		colors, colorsErr := requiredPipeIntegers(req.Envelope.Params, "skill_colors")
		counts, countsErr := requiredPipeIntegers(req.Envelope.Params, "skill_counts")
		if partnerErr != nil || colorsErr != nil || countsErr != nil || partner <= 0 || len(colors) != len(counts) || len(colors) == 0 || len(colors) > 6 {
			return badHero("invalid_hero_skill_levels")
		}
		changes := make([]apphero.HeroSkillLevelChange, len(colors))
		for index := range colors {
			changes[index] = apphero.HeroSkillLevelChange{Slot: colors[index], Count: counts[index]}
		}
		result, err := d.SkillLevels.SetAllSkillLevels(ctx, actor, partner, changes, req.Envelope.Operation)
		if err != nil {
			var refused apphero.HeroSkillLevelRefusalError
			if errors.As(err, &refused) {
				body := map[string]any{"skills": apphero.HeroSkillLevelsString(refused.SkillLevels), "is_success": int64(0), "skill_point": refused.SkillPoint, "skill_time": refused.SkillTime}
				return failureReply(refusalWithBodyCause(heroSkillLevelRefusalCode(refused.Reason), body, heroSkillLevelRefusalCause(partner, refused.Reason)))
			}
			return d.skillLevelRefusalBody(ctx, actor, partner, req.Envelope.Operation, failHeroSkillLevel(heroSkillLevelRequestError(partner, err)))
		}
		body := map[string]any{"skills": result.SkillString(), "is_success": result.SuccessValue(), "skill_point": result.SkillPoint, "skill_time": result.SkillTime}
		if !result.Success {
			return failureReply(refusalWithBodyCause(heroSkillLevelRefusalCode(result.RefusalReason), body, heroSkillLevelRefusalCause(partner, result.RefusalReason)))
		}
		return httpedge.Response{HTTPStatus: http.StatusOK, Body: body}
	case 2144:
		if d.Skills == nil {
			return failureReply(defect(nil))
		}
		if !onlyStockGameplayParams(req.Envelope.Params, "partner_id", "skill_index", "skill_item") {
			return badHero("invalid_hero_skill_choice")
		}
		partner, e1 := requiredInt64(req.Envelope.Params, "partner_id")
		slot, e2 := requiredInt64(req.Envelope.Params, "skill_index")
		book, e3 := requiredInt64(req.Envelope.Params, "skill_item")
		if e1 != nil || e2 != nil || e3 != nil || partner <= 0 || slot != 5 || book <= 0 {
			return badHero("invalid_hero_skill_choice")
		}
		result, e := d.Skills.ChangeSkill(ctx, actor, partner, slot, book, req.Envelope.Operation)
		if e != nil {
			return failHero(e)
		}
		return httpedge.Response{HTTPStatus: http.StatusOK, Body: map[string]any{"skill_ids": result.SkillIDs}}

	case 3116: // HERO_COLLOCATION is desired assignment, never a server toggle.
		if d.Bookmark == nil {
			return failureReply(defect(nil))
		}
		if !onlyStockGameplayParams(req.Envelope.Params, "partner_id", "is_like") {
			return badHero("invalid_hero_bookmark")
		}
		partner, e1 := requiredInt64(req.Envelope.Params, "partner_id")
		desired, e2 := requiredJSONBit(req.Envelope.Params, "is_like")
		if e1 != nil || e2 != nil || partner <= 0 || partner > 9007199254740991 {
			return badHero("invalid_hero_bookmark")
		}
		value := int64(0)
		if desired {
			value = 1
		}
		if _, e := d.Bookmark.SetBookmark(ctx, actor, partner, value, req.Envelope.Operation); e != nil {
			return failHero(e)
		}
		return httpedge.Response{HTTPStatus: http.StatusOK, Body: map[string]any{}}

	case 60: // SKIN_ON — CA7-3 acquire-or-select
		if d.Appearance == nil {
			return failureReply(defect(nil))
		}
		if !onlyStockGameplayParams(req.Envelope.Params, "partner_id", "item_id") {
			return badHero("invalid_hero_skin_on")
		}
		partnerID, e1 := requiredInt64(req.Envelope.Params, "partner_id")
		itemID, e2 := requiredInt64(req.Envelope.Params, "item_id")
		if e1 != nil || e2 != nil || partnerID <= 0 || itemID <= 0 {
			return badHero("invalid_hero_skin_on")
		}
		got, err := d.Appearance.SkinOn(ctx, actor, partnerID, itemID, req.Envelope.Operation)
		if err != nil {
			if errors.Is(err, apphero.ErrHeroSkinExperienceAlreadyOwned) {
				return failureReply(refusal(35035))
			}
			return failHero(err)
		}
		skins := make(map[string]any, len(got.Skins))
		for _, skin := range got.Skins {
			value := int64(-1)
			if skin.ExpiresAtUnix != nil {
				value = *skin.ExpiresAtUnix
			}
			skins[strconv.FormatInt(skin.ModelID, 10)] = value
		}
		hasSkin, isSkinOn, removeItem := int64(0), int64(0), int64(0)
		if len(got.Skins) > 0 {
			hasSkin = 1
		}
		if got.CurrentSkinID != 0 {
			isSkinOn = 1
		}
		if got.RemoveItem {
			removeItem = 1
		}
		// The stock callback assigns has_skin/is_skin_on/skin_id and reads remove_item unconditionally (PetAttributeWindow0.lua:1620-1629).
		body := map[string]any{
			"current_skin_id": got.CurrentSkinID,
			"has_skin":        hasSkin,
			"is_skin_on":      isSkinOn,
			"remove_item":     removeItem,
			"skin_id":         got.CurrentSkinID,
			"skin_ids":        skins,
		}
		return httpedge.Response{HTTPStatus: http.StatusOK, Body: body}
	case 68: // UNLOCK_DYNAMIC_CARD — CA7-4 paid type-2 LIVE convergence
		if d.LIVE == nil {
			return failureReply(defect(nil))
		}
		if !onlyStockGameplayParams(req.Envelope.Params, "partner_id", "model_id") {
			return badHero("invalid_hero_live_unlock")
		}
		partnerID, e1 := requiredInt64(req.Envelope.Params, "partner_id")
		modelID, e2 := requiredInt64(req.Envelope.Params, "model_id")
		if e1 != nil || e2 != nil || partnerID <= 0 || modelID <= 0 {
			return badHero("invalid_hero_live_unlock")
		}
		got, err := d.LIVE.UnlockLIVE(ctx, actor, partnerID, modelID, req.Envelope.Operation)
		if err != nil {
			return failHero(err)
		}
		if d.Economy == nil {
			return failureReply(defect(nil))
		}
		crystal, err := d.Economy.CurrentScalar(ctx, actor.PlayerID, "crystal", req.Envelope.Operation)
		if err != nil {
			return failureFromRows(nil, err)
		}
		models, states, err := liveStockStrings(got.LIVE)
		if err != nil {
			return failHero(err)
		}
		changes.Balance(ctx, "crystal", crystal)
		return httpedge.Response{HTTPStatus: http.StatusOK, Body: map[string]any{
			"unlocked_dynamic_card": models,
			"dynamic_card_state":    states,
		}}
	case 69: // SHOW_DYNAMIC_CARD — CA7-4 explicit desired show-state assignment
		if d.LIVE == nil {
			return failureReply(defect(nil))
		}
		if !onlyStockGameplayParams(req.Envelope.Params, "partner_id", "model_id", "is_show") {
			return badHero("invalid_hero_live_show")
		}
		partnerID, e1 := requiredInt64(req.Envelope.Params, "partner_id")
		modelID, e2 := requiredInt64(req.Envelope.Params, "model_id")
		show, e3 := requiredJSONBit(req.Envelope.Params, "is_show")
		if e1 != nil || e2 != nil || e3 != nil || partnerID <= 0 || modelID <= 0 {
			return badHero("invalid_hero_live_show")
		}
		if _, err := d.LIVE.SetLIVEShow(ctx, actor, partnerID, modelID, show, req.Envelope.Operation); err != nil {
			return failHero(err)
		}
		return httpedge.Response{HTTPStatus: http.StatusOK, Body: map[string]any{}}
	case 61: // SKIN_CANCEL — CA7-3 ordinary selector -> base
		if d.Appearance == nil {
			return failureReply(defect(nil))
		}
		if !onlyStockGameplayParams(req.Envelope.Params, "partner_id") {
			return badHero("invalid_hero_skin_cancel")
		}
		partnerID, err := requiredInt64(req.Envelope.Params, "partner_id")
		if err != nil || partnerID <= 0 {
			return badHero("invalid_hero_skin_cancel")
		}
		if _, err := d.Appearance.SkinCancel(ctx, actor, partnerID, req.Envelope.Operation); err != nil {
			return failHero(err)
		}
		return httpedge.Response{HTTPStatus: http.StatusOK, Body: map[string]any{}}
	case 2979: // USE_ILLUSION_SKIN_ITEM — CA7-3 independent presentation selector
		if d.Appearance == nil {
			return failureReply(defect(nil))
		}
		if !onlyStockGameplayParams(req.Envelope.Params, "partner_id", "item_id") {
			return badHero("invalid_hero_illusion")
		}
		partnerID, e1 := requiredInt64(req.Envelope.Params, "partner_id")
		itemID, e2 := requiredInt64(req.Envelope.Params, "item_id")
		if e1 != nil || e2 != nil || partnerID <= 0 || itemID < 0 {
			return badHero("invalid_hero_illusion")
		}
		got, err := d.Appearance.UseIllusionSkinItem(ctx, actor, partnerID, itemID, req.Envelope.Operation)
		if err != nil {
			return failHero(err)
		}
		return httpedge.Response{HTTPStatus: http.StatusOK, Body: map[string]any{"illusion_skin_id": got.IllusionSkinID}}
	case 49:
		if raw, ok := req.Envelope.Params["player_id"]; ok && raw != nil {
			pid, err := requiredInt64(req.Envelope.Params, "player_id")
			if err != nil || pid != int64(actor.PlayerID) {
				return failureReply(refusal(unprovenRefusalCode))
			}
		}
		if d.Roster != nil {
			body, err := d.Roster.Read(ctx, actor, req.Envelope.Operation, 49, 0)
			if err != nil {
				return failHero(err)
			}
			return httpedge.Response{HTTPStatus: 200, Body: body}
		}
		root, heroes, err := d.Service.RosterView(ctx, actor, req.Envelope.Operation.StartedAt)
		if err != nil {
			return failHero(err)
		}
		views := make([]heroproj.RosterHeroView, 0, len(heroes))
		for _, hero := range heroes {
			views = append(views, heroproj.RosterHeroView{Hero: hero.Hero, FumoLevels: hero.FumoLevels, Appearance: heroproj.AppearanceView{OwnerStateVersion: hero.Appearance.OwnerStateVersion, CurrentSkinID: hero.Appearance.CurrentSkinID, IllusionSkinID: hero.Appearance.IllusionSkinID, Skins: func() []heroproj.QualifiedSkinView {
				out := make([]heroproj.QualifiedSkinView, 0, len(hero.Appearance.Skins))
				for _, x := range hero.Appearance.Skins {
					out = append(out, heroproj.QualifiedSkinView{ModelID: x.ModelID, ExpiresAt: x.ExpiresAt})
				}
				return out
			}(), LIVE: func() []heroproj.QualifiedLIVEView {
				out := make([]heroproj.QualifiedLIVEView, 0, len(hero.Appearance.LIVE))
				for _, x := range hero.Appearance.LIVE {
					out = append(out, heroproj.QualifiedLIVEView{ModelID: x.ModelID, IsShow: x.IsShow})
				}
				return out
			}()}})
		}
		body, err := heroproj.StockRosterView(root.SortType, views)
		if err != nil {
			return failHero(err)
		}
		return httpedge.Response{HTTPStatus: http.StatusOK, Body: body}
	case 51: // POWERUP_HERO / Normal-Hero promotion (CA4-3B)
		if !onlyStockGameplayParams(req.Envelope.Params, "partner_id") {
			return badHero("invalid_hero_promotion")
		}
		partnerID, err := requiredInt64(req.Envelope.Params, "partner_id")
		if err != nil || partnerID <= 0 {
			return badHero("invalid_hero_promotion")
		}
		got, err := d.Service.PowerUpHero(ctx, actor, partnerID, req.Envelope.Operation)
		if err != nil {
			return failHero(err)
		}
		return httpedge.Response{HTTPStatus: http.StatusOK, Body: heroPromotionResponse(ctx, got)}
	case 57: // ONE_CLICK_JINJIE / one-click promotion-or-collect (CA4-3B)
		if !onlyStockGameplayParams(req.Envelope.Params, "partner_id") {
			return badHero("invalid_hero_one_click_jinjie")
		}
		partnerID, err := requiredInt64(req.Envelope.Params, "partner_id")
		if err != nil || partnerID <= 0 {
			return badHero("invalid_hero_one_click_jinjie")
		}
		got, err := d.Service.OneClickJinjie(ctx, actor, partnerID, req.Envelope.Operation)
		if err != nil {
			return failHero(err)
		}
		return httpedge.Response{HTTPStatus: http.StatusOK, Body: heroPromotionResponse(ctx, got)}
	case 52: // EVOLVE_HERO
		if !onlyStockGameplayParams(req.Envelope.Params, "partner_id") {
			return badHero("invalid_hero_evolve")
		}
		partnerID, err := requiredInt64(req.Envelope.Params, "partner_id")
		if err != nil || partnerID <= 0 {
			return badHero("invalid_hero_evolve")
		}
		if err := d.Service.Evolve(ctx, actor, partnerID, req.Envelope.Operation); err != nil {
			return failHero(err)
		}
		return httpedge.Response{HTTPStatus: http.StatusOK, Body: map[string]any{}}
	case 54: // SET_HERO_EQUIP (CA4-5 shared Normal/Super production wire)
		if !onlyStockGameplayParams(req.Envelope.Params, "partner_id", "equip_index") {
			return badHero("invalid_hero_equip")
		}
		partnerID, e1 := requiredInt64(req.Envelope.Params, "partner_id")
		equipIndex, e2 := requiredInt64(req.Envelope.Params, "equip_index")
		if e1 != nil || e2 != nil || partnerID <= 0 || equipIndex < 1 || equipIndex > character.HeroEquipmentSlotCount {
			return badHero("invalid_hero_equip")
		}
		got, err := d.Service.EquipItem(ctx, actor, partnerID, equipIndex, req.Envelope.Operation)
		if err != nil {
			return failHero(err)
		}
		if got.AlreadyEquipped {
			return httpedge.Response{HTTPStatus: http.StatusOK, Body: map[string]any{"error_code": int64(30001)}}
		}
		body := map[string]any{}
		for k, v := range got.MissionChanges {
			body[k] = v
		}
		return httpedge.Response{HTTPStatus: http.StatusOK, Body: body}
	case 62: // ONE_KEY_HERO_EQUIP (CA4-5 production-qualified Normal-only wire)
		if !onlyStockGameplayParams(req.Envelope.Params, "partner_id") {
			return badHero("invalid_hero_one_key_equip")
		}
		partnerID, err := requiredInt64(req.Envelope.Params, "partner_id")
		if err != nil || partnerID <= 0 {
			return badHero("invalid_hero_one_key_equip")
		}
		got, err := d.Service.OneKeyEquip(ctx, actor, partnerID, req.Envelope.Operation)
		if err != nil {
			return failHero(err)
		}
		if d.Economy == nil {
			return failureReply(defect(nil))
		}
		mana, err := d.Economy.CurrentScalar(ctx, actor.PlayerID, "mana", req.Envelope.Operation)
		if err != nil {
			return failureFromRows(nil, err)
		}
		equips := make([]any, character.HeroEquipmentSlotCount)
		for i, v := range got.Equipment {
			equips[i] = v
		}
		changes.Balance(ctx, "mana", mana)
		return httpedge.Response{HTTPStatus: http.StatusOK, Body: map[string]any{"equips": equips}}
	case 58: // FUMO_EQUIP / Hero Fumo (CA4-3A)
		if !onlyStockGameplayParams(req.Envelope.Params, "partner_id", "equip_index", "materials") {
			return badHero("invalid_hero_fumo")
		}
		partnerID, e1 := requiredInt64(req.Envelope.Params, "partner_id")
		equipIndex, e2 := requiredInt64(req.Envelope.Params, "equip_index")
		materials, e3 := decodeHeroFumoMaterials(req.Envelope.Params["materials"])
		if e1 != nil || e2 != nil || e3 != nil || partnerID <= 0 || equipIndex < 1 || equipIndex > character.HeroEquipmentSlotCount {
			return badHero("invalid_hero_fumo")
		}
		got, err := d.Service.FeedFumo(ctx, actor, partnerID, equipIndex, materials, req.Envelope.Operation)
		if err != nil {
			return failHero(err)
		}
		if d.Economy == nil {
			return failureReply(defect(nil))
		}
		mana, err := d.Economy.CurrentScalar(ctx, actor.PlayerID, "mana", req.Envelope.Operation)
		if err != nil {
			return failureFromRows(nil, err)
		}
		levels := make([]any, character.HeroEquipmentSlotCount)
		for i, v := range got.Levels {
			levels[i] = v
		}
		changes.Balance(ctx, "mana", mana)
		return httpedge.Response{HTTPStatus: http.StatusOK, Body: map[string]any{"fumo": got.Fumo, "fumo_lev": levels}}
	case 55: // USE_EXP_ITEM
		if !onlyStockGameplayParams(req.Envelope.Params, "item_id", "partner_id", "item_num", "total_num") {
			return badHero("invalid_hero_exp_item")
		}
		itemID, e1 := requiredInt64(req.Envelope.Params, "item_id")
		partnerID, e2 := requiredInt64(req.Envelope.Params, "partner_id")
		itemNum, e3 := requiredInt64(req.Envelope.Params, "item_num")
		totalNum, e4 := requiredInt64(req.Envelope.Params, "total_num")
		if e1 != nil || e2 != nil || e3 != nil || e4 != nil || itemID <= 0 || partnerID <= 0 || itemNum <= 0 || totalNum < 0 {
			return badHero("invalid_hero_exp_item")
		}
		got, err := d.Service.UseExpItem(ctx, actor, partnerID, itemID, itemNum, req.Envelope.Operation)
		if err != nil {
			return failHero(err)
		}
		return httpedge.Response{HTTPStatus: http.StatusOK, Body: map[string]any{"item_id": itemID, "partner_exp": got.Exp, "total_num": got.Remaining[itemID]}}
	case 63: // USE_EXP_ITEMS
		if !onlyStockGameplayParams(req.Envelope.Params, "items", "partner_id") {
			return badHero("invalid_hero_exp_items")
		}
		partnerID, err := requiredInt64(req.Envelope.Params, "partner_id")
		if err != nil || partnerID <= 0 {
			return badHero("invalid_hero_exp_items")
		}
		items, err := decodeHeroExpItems(req.Envelope.Params["items"])
		if err != nil {
			return badHero("invalid_hero_exp_items")
		}
		if _, err := d.Service.UseExpItems(ctx, actor, partnerID, items, req.Envelope.Operation); err != nil {
			return failHero(err)
		}
		return httpedge.Response{HTTPStatus: http.StatusOK, Body: map[string]any{}}
	case 59: // STONE_SUMMON_HERO; current-client collection admission in production.
		if !onlyStockGameplayParams(req.Envelope.Params, "table_id", "stone", "stone_num") {
			return badHero("invalid_hero_summon")
		}
		tableID, e1 := requiredInt64(req.Envelope.Params, "table_id")
		stoneID, e2 := requiredInt64(req.Envelope.Params, "stone")
		stoneNum, e3 := requiredInt64(req.Envelope.Params, "stone_num")
		if e1 != nil || e2 != nil || e3 != nil || tableID <= 0 || stoneID <= 0 || stoneNum <= 0 {
			return badHero("invalid_hero_summon")
		}
		if d.Economy == nil {
			return failureReply(defect(nil))
		}
		h, err := d.Service.SummonNormal(ctx, actor, tableID, stoneID, stoneNum, req.Envelope.Operation)
		if err != nil {
			return failHero(err)
		}
		body, err := heroproj.StockAwardHero(h)
		if err != nil {
			return failHero(err)
		}
		mana, err := d.Economy.CurrentScalar(ctx, actor.PlayerID, "mana", req.Envelope.Operation)
		if err != nil {
			return failureFromRows(nil, err)
		}
		changes.Balance(ctx, "mana", mana)
		return httpedge.Response{HTTPStatus: http.StatusOK, Body: body}
	case 304: // UPGRADE_SUPER_EQUIP (CA4-5)
		if !onlyStockGameplayParams(req.Envelope.Params, "partner_id", "equip_index", "enhance_times") {
			return badHero("invalid_super_equip_enhance")
		}
		partnerID, e1 := requiredInt64(req.Envelope.Params, "partner_id")
		equipIndex, e2 := requiredInt64(req.Envelope.Params, "equip_index")
		enhanceTimes, e3 := requiredInt64(req.Envelope.Params, "enhance_times")
		if e1 != nil || e2 != nil || e3 != nil || partnerID <= 0 || equipIndex < 1 || equipIndex > character.HeroEquipmentSlotCount || enhanceTimes <= 0 {
			return badHero("invalid_super_equip_enhance")
		}
		if _, err := d.Service.EnhanceSuperEquipment(ctx, actor, partnerID, equipIndex, enhanceTimes, req.Envelope.Operation); err != nil {
			return failHero(err)
		}
		return httpedge.Response{HTTPStatus: http.StatusOK, Body: map[string]any{}}
	case 305: // SUMMON_SUPER_HERO / Vows (I9-3F)
		if !onlyStockGameplayParams(req.Envelope.Params, "table_id") {
			return badHero("invalid_vows_create")
		}
		tableID, err := requiredInt64(req.Envelope.Params, "table_id")
		if err != nil || tableID <= 0 {
			return badHero("invalid_vows_create")
		}
		h, err := d.Service.CreateVows(ctx, actor, tableID, req.Envelope.Operation)
		if err != nil {
			return failHero(err)
		}
		partner, err := heroproj.StockAwardHero(h)
		if err != nil {
			return failHero(err)
		}
		return httpedge.Response{HTTPStatus: http.StatusOK, Body: map[string]any{"partner_info": partner}}
	case 67: // LOAD_HERO_PIECES
		if !onlyStockGameplayParams(req.Envelope.Params) {
			return badHero("invalid_hero_pieces")
		}
		pieces, err := d.Service.HeroPieces(ctx, actor, req.Envelope.Operation)
		if err != nil {
			return failHero(err)
		}
		body := make(map[string]any, len(pieces))
		for origin, qty := range pieces {
			body[strconv.FormatInt(origin, 10)] = qty
		}
		return httpedge.Response{HTTPStatus: http.StatusOK, Body: body}
	case 88: // BACKPACK_SORT_TYPE
		sortType, err := requiredInt64(req.Envelope.Params, "sort_type")
		if err != nil {
			return badHero("invalid_backpack_sort_type")
		}
		if sortType < 0 || sortType > character.MaxBackpackSortType {
			return failureReply(refusal(unprovenRefusalCode))
		}
		if err := d.Service.SaveBackpackSortType(ctx, actor, sortType, req.Envelope.Operation); err != nil {
			return failHero(err)
		}
		return httpedge.Response{HTTPStatus: http.StatusOK, Body: map[string]any{}}
	case 89:
		sortType, err := requiredInt64(req.Envelope.Params, "sort_type")
		if err != nil || sortType < 0 || sortType > character.MaxSortType {
			return badHero("invalid_hero_sort_type")
		}
		if err := d.Service.SaveSortType(ctx, actor, sortType, req.Envelope.Operation); err != nil {
			return failHero(err)
		}
		return httpedge.Response{HTTPStatus: http.StatusOK, Body: map[string]any{}}
	default:
		return failureReply(refusal(unprovenRefusalCode))
	}
}
func (d HeroDispatcher) actor(ctx context.Context, req httpedge.DispatchRequest) (identity.ActorContext, *httpedge.Response) {
	if d.Authority == nil {
		r := failureReply(defect(nil))
		return identity.ActorContext{}, &r
	}
	if req.Envelope.Claims.Token == "" {
		r := failureReply(sessionFailure())
		return identity.ActorContext{}, &r
	}
	a, err := resolveGameplayActor(ctx, d.Authority, req.Envelope.Claims.Token, req.Envelope.ReceivedAt)
	if err != nil {
		r := authFailure(err)
		return identity.ActorContext{}, &r
	}
	if req.Envelope.Claims.Region != int64(a.LogicalServerID) {
		r := failureReply(refusal(unprovenRefusalCode))
		return identity.ActorContext{}, &r
	}
	return a, nil
}
func onlyHeroParams(params map[string]any, allowed ...string) bool {
	set := make(map[string]struct{}, len(allowed))
	for _, k := range allowed {
		set[k] = struct{}{}
	}
	for k := range params {
		if _, ok := set[k]; !ok {
			return false
		}
	}
	return true
}

func decodeHeroFumoMaterials(raw any) ([]int64, error) {
	rows, ok := raw.([]any)
	if !ok || len(rows) == 0 {
		return nil, errors.New("invalid Hero Fumo material list")
	}
	out := make([]int64, 0, len(rows))
	for _, v := range rows {
		id, err := requiredInt64(map[string]any{"item": v}, "item")
		if err != nil || id <= 0 {
			return nil, errors.New("invalid Hero Fumo material")
		}
		out = append(out, id)
	}
	return out, nil
}

func decodeHeroExpItems(raw any) ([]appi5.HeroExpItemDebit, error) {
	rows, ok := raw.([]any)
	if !ok || len(rows) == 0 || len(rows) > 5 {
		return nil, errors.New("invalid Hero EXP item list")
	}
	out := make([]appi5.HeroExpItemDebit, 0, len(rows))
	seen := make(map[int64]struct{}, len(rows))
	for _, rawRow := range rows {
		row, ok := rawRow.(map[string]any)
		if !ok || !onlyHeroParams(row, "item_id", "item_num") || len(row) != 2 {
			return nil, errors.New("invalid Hero EXP item row")
		}
		id, e1 := requiredInt64(row, "item_id")
		n, e2 := requiredInt64(row, "item_num")
		if e1 != nil || e2 != nil || id <= 0 || n <= 0 {
			return nil, errors.New("invalid Hero EXP item row")
		}
		if _, ok := seen[id]; ok {
			return nil, errors.New("duplicate Hero EXP item")
		}
		seen[id] = struct{}{}
		out = append(out, appi5.HeroExpItemDebit{ItemID: id, Count: n})
	}
	return out, nil
}

func heroPromotionResponse(ctx context.Context, got apphero.HeroPromotionResult) map[string]any {
	body := map[string]any{}
	if len(got.RestoreItems) > 0 {
		rows := make([]any, 0, len(got.RestoreItems))
		for _, award := range got.RestoreItems {
			rows = append(rows, map[string]any{"table_id": award.TableID, "item_num": award.ItemNum})
		}
		body["restore_items"] = rows
	}
	if got.ManaAfter != nil {
		changes.Balance(ctx, "mana", *got.ManaAfter)
	}
	for key, value := range changes.RecordedMissions(ctx) {
		body[key] = value
	}
	return body
}

func requiredJSONBit(params map[string]any, key string) (bool, error) {
	raw, ok := params[key]
	if !ok {
		return false, errors.New("missing " + key)
	}
	n, ok := raw.(json.Number)
	if !ok {
		return false, errors.New("invalid " + key + " wire type")
	}
	v, err := n.Int64()
	if err != nil || (v != 0 && v != 1) {
		return false, errors.New("invalid " + key + " wire value")
	}
	return v == 1, nil
}

func liveStockStrings(in []apphero.LIVEResultState) (string, string, error) {
	models := make([]string, 0, len(in))
	states := make([]string, 0, len(in))
	var prior int64
	for i, row := range in {
		if row.ModelID <= 0 || (i > 0 && row.ModelID <= prior) {
			return "", "", errors.New("invalid Hero LIVE projection")
		}
		prior = row.ModelID
		models = append(models, strconv.FormatInt(row.ModelID, 10))
		if row.IsShow {
			states = append(states, "1")
		} else {
			states = append(states, "0")
		}
	}
	return strings.Join(models, "|"), strings.Join(states, "|"), nil
}

func requiredPipeIntegers(params map[string]any, key string) ([]int64, error) {
	value, ok := params[key].(string)
	if !ok {
		// xyd.luaStringMerge returns a one-element list as the bare number, not a string.
		single, err := requiredInt64(params, key)
		if err != nil {
			return nil, err
		}
		return []int64{single}, nil
	}
	if value == "" {
		return nil, errors.New("missing stock integer list")
	}
	parts := strings.Split(value, "|")
	values := make([]int64, len(parts))
	for index, part := range parts {
		parsed, err := strconv.ParseInt(part, 10, 64)
		if err != nil {
			return nil, err
		}
		values[index] = parsed
	}
	return values, nil
}

var heroFailureRows = []failureRow{
	{match: economy.ErrInsufficientBalance, class: failureRefusal, balance: true},
	{match: apphero.ErrHeroAppearanceUnavailable, class: failureRefusal, code: unprovenRefusalCode},
	{match: apphero.ErrHeroExpMax, class: failureRefusal, code: unprovenRefusalCode},
	{match: apphero.ErrHeroEvolutionUnavailable, class: failureRefusal, code: unprovenRefusalCode},
	{match: apphero.ErrHeroPrerequisites, class: failureRefusal, code: unprovenRefusalCode},
	{match: apphero.ErrHeroNotFound, class: failureRefusal, code: unprovenRefusalCode},
	{match: apphero.ErrHeroCapacityExceeded, class: failureRefusal, code: unprovenRefusalCode},
	{match: apphero.ErrHeroDuplicateOrigin, class: failureRefusal, code: unprovenRefusalCode},
	{match: apphero.ErrHeroAcquisitionInvalid, class: failureMalformed, detail: "hero_operation_rejected"},
	{match: apphero.ErrHeroVowsLevel, class: failureRefusal, code: unprovenRefusalCode},
	{match: apphero.ErrHeroEquipmentUnavailable, class: failureRefusal, code: unprovenRefusalCode},
	{match: apphero.ErrHeroFumoUnavailable, class: failureRefusal, code: unprovenRefusalCode},
	{match: apphero.ErrHeroPromotionUnavailable, class: failureRefusal, code: unprovenRefusalCode},
	{match: apphero.ErrHeroPromotionPrerequisites, class: failureRefusal, code: unprovenRefusalCode},
	{match: apphero.ErrHeroPromotionCorruptState, class: failureDefect},
	{match: apphero.ErrHeroContentInactive, class: failureRefusal, code: unprovenRefusalCode},
	{match: apphero.ErrAppearanceContentInactive, class: failureRefusal, code: unprovenRefusalCode},
	{match: apphero.ErrHeroProgressionContentInactive, class: failureRefusal, code: unprovenRefusalCode},
	{match: apphero.ErrHeroEquipmentContentInactive, class: failureRefusal, code: unprovenRefusalCode},
	{match: apphero.ErrHeroFumoContentInactive, class: failureRefusal, code: unprovenRefusalCode},
	{match: apphero.ErrHeroPromotionContentInactive, class: failureRefusal, code: unprovenRefusalCode},
	{match: apphero.ErrHeroCapacityUnavailable, class: failureDefect},
}

var heroSkillLevelFailureRows = []failureRow{
	{match: apphero.ErrHeroSkillLevelRequest, class: failureMalformed, detail: "invalid_hero_skill_level"},
	{match: apphero.ErrHeroSkillLevelInactive, class: failureRefusal, code: unprovenRefusalCode},
	{match: apphero.ErrHeroSkillLevelStaleTime, class: failureRefusal, code: staleConflictCode},
}

func failHeroSkillLevel(err error) httpedge.Response {
	if classified := classifyFailure(heroSkillLevelFailureRows, err); classified != nil {
		return failureReply(classified)
	}
	return failHero(err)
}

// heroSkillLevelRefusalCode applies D5 C11 to an unsuccessful skill-level
// result: the coin wallet has its own code, every other permanent cause is
// unproven.
func heroSkillLevelRefusalCode(reason apphero.HeroSkillLevelRefusal) int64 {
	if reason == apphero.HeroSkillLevelRefusalInsufficientMana {
		return insufficientCoinCode
	}
	return unprovenRefusalCode
}

// heroSkillLevelRefusalCause names the hero and the refusal reason in the
// journal only, so the next real-client miss is readable without the request
// parameters (bug #145: five MID 39 refusals logged no cause).
func heroSkillLevelRefusalCause(partner int64, reason apphero.HeroSkillLevelRefusal) error {
	return fmt.Errorf("MID 39 hero=%d skill levels refused: %s", partner, reason)
}

// heroSkillLevelRequestError names the hero on the error path too. The wrapper
// keeps errors.Is/As classification intact; only the journal-visible cause
// changes.
func heroSkillLevelRequestError(partner int64, err error) error {
	return fmt.Errorf("MID 39 hero=%d skill levels failed: %w", partner, err)
}

// skillLevelRefusalBody fills the MID 39 fields the stock callback reads
// unconditionally (C2/A-126). A 400 malformed reply stays bodyless; every other
// non-200 reply is enriched from the player's committed state. When one owner
// read fails only the parts that could be read are written, and when nothing can
// be read the error class is kept as it arrived.
func (d HeroDispatcher) skillLevelRefusalBody(ctx context.Context, actor identity.ActorContext, partner int64, op operation.Context, refusal httpedge.Response) httpedge.Response {
	if refusal.HTTPStatus == http.StatusBadRequest || refusal.Body == nil || d.SkillLevels == nil {
		return refusal
	}
	if _, written := refusal.Body["skills"]; written {
		return refusal
	}
	view, err := d.SkillLevels.SkillLevelView(ctx, actor, partner, op)
	if err != nil {
		return refusal
	}
	if view.SkillLevelsKnown {
		refusal.Body["skills"] = apphero.HeroSkillLevelResult{SkillLevels: view.SkillLevels}.SkillString()
	}
	refusal.Body["is_success"] = int64(0)
	if view.SkillPointKnown {
		refusal.Body["skill_point"] = view.SkillPoint
		refusal.Body["skill_time"] = view.SkillTime
	}
	return refusal
}

func badHero(code string) httpedge.Response {
	return failureReply(malformed(code))
}

func failHero(err error) httpedge.Response {
	return failureFromRows(heroFailureRows, err)
}
