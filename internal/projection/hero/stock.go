package hero

import (
	"errors"
	"strconv"
	"strings"
	"time"

	"gxb.local/backend/v2/internal/domain/bookskill"
	"gxb.local/backend/v2/internal/domain/character"
	"gxb.local/backend/v2/internal/domain/course"
	"gxb.local/backend/v2/internal/domain/dormhouse"
	"gxb.local/backend/v2/internal/domain/elementequipment"
	"gxb.local/backend/v2/internal/domain/heroevolution"
	"gxb.local/backend/v2/internal/domain/inscription"
	"gxb.local/backend/v2/internal/domain/librarylocal"
	"gxb.local/backend/v2/internal/domain/spirit"
)

type QualifiedSkinView struct {
	ModelID   int64
	ExpiresAt *time.Time
}

type QualifiedLIVEView struct {
	ModelID int64
	IsShow  bool
}

type AppearanceView struct {
	OwnerStateVersion int64
	CurrentSkinID     int64
	IllusionSkinID    int64
	Skins             []QualifiedSkinView
	LIVE              []QualifiedLIVEView
}

type RosterHeroView struct {
	Hero       character.Hero
	FumoLevels character.HeroFumoSlots
	Appearance AppearanceView
}

func StockHero(h character.Hero) (map[string]any, error) {
	if err := h.Validate(); err != nil {
		return nil, err
	}
	skills := make([]any, 6)
	ids := make([]any, 6)
	for i := range h.RawSkills.Levels {
		skills[i] = h.RawSkills.Levels[i]
		ids[i] = h.RawSkills.ChoiceIDs[i]
	}
	equips := make([]any, character.HeroEquipmentSlotCount)
	fumos := make([]any, character.HeroEquipmentSlotCount)
	for i, v := range h.Equipment {
		equips[i] = v
		fumos[i] = h.Fumo[i]
	}
	out := map[string]any{
		"partner_id": h.PartnerID, "table_id": h.TableID, "star": h.Star, "lev": h.Level, "exp": h.Exp, "color": h.Color,
		"skills": skills, "skill_ids": ids, "equips": equips, "fumos": fumos,
		"is_like":       h.IsLike,
		"practice_attr": []any{h.Practice[0], h.Practice[1], h.Practice[2]},
	}
	if h.Kind == character.SuperHero {
		out["partner_type"] = int64(2)
	}
	if _, ok := out["spirit_item"]; ok {
		return nil, errors.New("hero projection: spirit_item must be omitted")
	}
	return out, nil
}

// StockHeroDetail is one Hero as the stock detail window indexes it: the
// qualified effective appearance and the raw twice-awake stage, which the
// roster format carries but the plain roster row does not.
func StockHeroDetail(h character.Hero, appearance *AppearanceView, twiceAwakeStage *int64) (map[string]any, error) {
	out, err := StockHero(h)
	if err != nil {
		return nil, err
	}
	if appearance != nil {
		if err := applyAppearance(out, h, *appearance); err != nil {
			return nil, err
		}
	}
	if twiceAwakeStage != nil {
		out["twice_awake_stage"] = *twiceAwakeStage
	}
	return out, nil
}

func StockHeroWithFumoLevels(h character.Hero, levels character.HeroFumoSlots) (map[string]any, error) {
	out, err := StockHero(h)
	if err != nil {
		return nil, err
	}
	if h.Kind != character.NormalHero {
		return out, nil
	}
	if err := levels.Validate(); err != nil {
		return nil, err
	}
	wireLevels := make([]any, character.HeroEquipmentSlotCount)
	for i, v := range levels {
		wireLevels[i] = v
	}
	out["fumo_levels"] = wireLevels
	return out, nil
}

// StockAwardHero is the row a reply sends for a hero its transaction just
// created (summon, box, event, sign-in, campaign, march, shop or stone pull).
// It carries the MID 49 roster keys for that hero: the shared roster builders
// plus the fresh owner facets CharacterBirth writes for every new Hero. The
// rating window reads house_id without a default, so a missing dorm block
// crashes HeroMainWindow.updateFuncBtn in didOpen (bug #151).
func StockAwardHero(h character.Hero) (map[string]any, error) {
	out, err := StockHeroWithFumoLevels(h, character.HeroFumoSlots{})
	if err != nil {
		return nil, err
	}
	appearance := AppearanceView{OwnerStateVersion: h.StateVersion, CurrentSkinID: h.CurrentSkinID, IllusionSkinID: h.IllusionSkinID}
	if err := applyAppearance(out, h, appearance); err != nil {
		return nil, err
	}

	library := librarylocal.HeroFacts{Ref: h.Ref()}
	out["favor_degree"] = library.Favor
	out["is_married"] = int64(0)
	out["feed_attrs"] = library.Applied
	out["collect_quality_stage"] = library.QualityStage
	out["collect_star_stage"] = library.StarStage
	out["is_board"] = int64(0)
	out["board_card"] = int64(librarylocal.CardNormal)
	out["board_model_id"] = int64(0)

	dorm := dormhouse.HeroFacts{}
	out["house_id"] = dorm.HouseID
	out["house_table_id"] = int64(0)
	out["house_comfort"] = int64(0)
	out["house_expand_lev"] = int64(0)
	out["house_equips"] = dorm.Equipment

	// shortcut: book_shelf_lev is the player's bookshelf level and this
	// projection has no queryer, so it stays at the fresh content seed until
	// the next roster read; upgrade if the book tab must be exact at once.
	out["skill_book_info"] = map[string]int64{}
	out["book_shelf_lev"] = bookskill.Seed().Buildings[4].Level

	out["inscript_items"] = inscription.SeedHero().Wire()

	courseArrays := map[string][]int64{"courses": {}, "courses_progress": {}, "courses_skill": {}, "courses_quality": {}, "courses_exp": {}}
	for _, record := range course.SeedHero().Courses {
		courseArrays["courses"] = append(courseArrays["courses"], record.ID)
		courseArrays["courses_progress"] = append(courseArrays["courses_progress"], record.Progress)
		courseArrays["courses_skill"] = append(courseArrays["courses_skill"], record.Skill)
		courseArrays["courses_quality"] = append(courseArrays["courses_quality"], record.Quality)
		courseArrays["courses_exp"] = append(courseArrays["courses_exp"], record.EXP)
	}
	for key, value := range courseArrays {
		out[key] = value
	}

	spiritFacts := spirit.SeedHero()
	out["spirit_equip"] = spiritFacts.Slots
	out["spirit_item"] = [6]map[string]any{{}, {}, {}, {}, {}, {}}

	for key, value := range elementequipment.SeedHero().Wire() {
		out[key] = value
	}
	for key, value := range heroevolution.Seed().Wire() {
		out[key] = value
	}
	out["twice_awake_stage"] = int64(0)
	out["region_arena_times"] = int64(0)
	return out, nil
}

// illusionSkinWire maps the stored default -1 onto the selector the client's
// skin tab indexes (skinDatas[illusion+1]); it reads skinDatas[0] on -1.
func illusionSkinWire(h character.Hero, stored int64) int64 {
	if stored >= 0 {
		return stored
	}
	if h.TableID != h.OriginTableID {
		return 1
	}
	return 0
}

func applyAppearance(out map[string]any, h character.Hero, appearance AppearanceView) error {
	if out == nil || appearance.OwnerStateVersion <= 0 || appearance.OwnerStateVersion != h.StateVersion || appearance.CurrentSkinID < 0 || appearance.IllusionSkinID < -1 {
		return errors.New("hero projection: invalid effective appearance")
	}
	skins := make(map[string]any, len(appearance.Skins))
	for _, skin := range appearance.Skins {
		value := int64(-1)
		if skin.ExpiresAt != nil {
			value = skin.ExpiresAt.UTC().Unix()
			if value <= 0 {
				return errors.New("hero projection: invalid timed skin expiry")
			}
		}
		skins[strconv.FormatInt(skin.ModelID, 10)] = value
	}
	out["current_skin_id"] = appearance.CurrentSkinID
	out["illusion_skin_id"] = illusionSkinWire(h, appearance.IllusionSkinID)
	out["skin_ids"] = skins
	if h.Kind == character.NormalHero {
		models := make([]string, 0, len(appearance.LIVE))
		states := make([]string, 0, len(appearance.LIVE))
		for _, live := range appearance.LIVE {
			models = append(models, strconv.FormatInt(live.ModelID, 10))
			if live.IsShow {
				states = append(states, "1")
			} else {
				states = append(states, "0")
			}
		}
		out["unlocked_dynamic_card"] = strings.Join(models, "|")
		out["dynamic_card_state"] = strings.Join(states, "|")
	}
	return nil
}

func StockRosterView(sortType int64, views []RosterHeroView) (map[string]any, error) {
	if sortType < 0 || sortType > character.MaxSortType {
		return nil, errors.New("hero projection: invalid sort type")
	}
	rows := make(map[string]any, len(views))
	for _, view := range views {
		m, err := StockHeroWithFumoLevels(view.Hero, view.FumoLevels)
		if err != nil {
			return nil, err
		}
		if err := applyAppearance(m, view.Hero, view.Appearance); err != nil {
			return nil, err
		}
		rows[strconv.FormatInt(view.Hero.PartnerID, 10)] = m
	}
	return map[string]any{"sort_type": sortType, "heros": rows}, nil
}

func StockRoster(sortType int64, heroes []character.Hero) (map[string]any, error) {
	if sortType < 0 || sortType > character.MaxSortType {
		return nil, errors.New("hero projection: invalid sort type")
	}
	rows := make(map[string]any, len(heroes))
	for _, h := range heroes {
		m, err := StockHero(h)
		if err != nil {
			return nil, err
		}
		rows[strconv.FormatInt(h.PartnerID, 10)] = m
	}
	return map[string]any{"sort_type": sortType, "heros": rows}, nil
}
