package zhuge

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"

	cd "gxb.local/backend/v2/internal/domain/combat"
)

// The 2198 type 7 fight is the stock 5-hero/1-pet team against the battle
// table's monster waves, run by the server-report combat mode built for the
// 1083 tournament. The stage is the maze point and its chosen dialog; the
// chosen team is not part of the START identity (START_REPLAY_GUARD_V1), so a
// retried open START replays the frozen fight. A terminal loss releases the
// stage, and the player may retry with another team.
const (
	BattleCampaignType int64 = 51 // xyd.CampaignType.ZHUGE_ENEMY
	BattleFamily             = "ZHUGE_ENEMY"
	BattleGeneration         = "zhuge/enemy"
	BattleTransform          = "ZHUGE_TEAM_TEMPLATE_V1"
	BattleHeroMax      int64 = 5 // xyd.MAX_TEAM_MEMBER_NUM
	BattleLevel        int64 = 100
	BattleColor        int64 = 16 // xyd.EquipQuality.RED
)

// BattleStage is the frozen identity of one 2198 type 7 fight.
type BattleStage struct {
	OccurrenceID int64
	PlayerID     int64
	Index        int64
	EventID      int64
	DialogID     int64
	FightID      int64
}

// Locator is the combat slot of this stage: one occurrence and player, one
// maze point and dialog. A terminal attempt frees the slot for a retry.
func (s BattleStage) Locator() cd.Locator {
	return cd.Locator{
		DomainKind:     BattleFamily,
		AuthorityScope: strconv.FormatInt(s.OccurrenceID, 10),
		DomainLocator:  fmt.Sprintf("%d:%d:%d:%d", s.PlayerID, s.Index, s.EventID, s.DialogID),
	}
}

// GenerationRef pins the occurrence's fight generation.
func (s BattleStage) GenerationRef() string {
	return fmt.Sprintf("%s/%d", BattleGeneration, s.OccurrenceID)
}

// Fingerprint is the stage identity the START compares. It deliberately omits
// the chosen team so a changed team on an open stage replays the frozen START.
func (s BattleStage) Fingerprint() (string, error) {
	raw, err := cd.CanonicalJSON(map[string]any{
		"occurrence": s.OccurrenceID, "player": s.PlayerID, "index": s.Index,
		"event": s.EventID, "dialog": s.DialogID, "fight": s.FightID,
	})
	if err != nil {
		return "", ErrInvalid
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

// BattleSelection is the validated team and fight of one type 7 dialog.
type BattleSelection struct {
	FightID int64
	Heroes  []MemberInfo
	Pet     *MemberInfo
}

// BattleResult is the server-resolved fight a type 7 dialog settles.
type BattleResult struct {
	Report string
	Star   int64
	// Dead lists the init ids of selected members whose report fighter died.
	Dead []int64
}

// SelectBattleTeam validates the 2198 type 7 request against the current maze
// point, the dialog row and the roster. Team entries are init ids of living
// non-pet members; the optional pet is a living pet member. Nothing is
// invented: an unknown, dead, duplicated or wrong-kind member refuses.
func SelectBattleTeam(state State, catalog Catalog, eventID, dialogID, index int64, params EndDialogParams) (BattleSelection, error) {
	point, present := pointAt(state, index)
	if !present || point.EventID == 0 || point.EventID != eventID || !onPage(state, index) {
		return BattleSelection{}, fmt.Errorf("%w: event %d at %d", ErrRefused, eventID, index)
	}
	if point.DialogID != dialogID {
		return BattleSelection{}, fmt.Errorf("%w: dialog %d is not current", ErrRefused, dialogID)
	}
	dialog, found := catalog.Dialog(dialogID)
	if !found {
		return BattleSelection{}, fmt.Errorf("%w: dialog %d", ErrUnavailable, dialogID)
	}
	if dialog.ResultType != 7 || dialog.ResultNum <= 0 {
		return BattleSelection{}, fmt.Errorf("%w: dialog %d is not a battle", ErrRefused, dialogID)
	}
	if params.PartnerID != 0 || params.OpenIndex != 0 {
		return BattleSelection{}, fmt.Errorf("%w: battle params", ErrInvalid)
	}
	if len(params.Team) == 0 || int64(len(params.Team)) > BattleHeroMax {
		return BattleSelection{}, fmt.Errorf("%w: battle team %d", ErrRefused, len(params.Team))
	}
	seen := make(map[int64]bool, len(params.Team)+1)
	heroes := make([]MemberInfo, 0, len(params.Team))
	for _, initID := range params.Team {
		if seen[initID] {
			return BattleSelection{}, fmt.Errorf("%w: member %d duplicate", ErrRefused, initID)
		}
		position, found := memberByInit(state.Members, initID)
		if !found {
			return BattleSelection{}, fmt.Errorf("%w: member %d", ErrRefused, initID)
		}
		member := state.Members[position]
		if member.PartnerType == 2 || member.PartnerType == 3 {
			return BattleSelection{}, fmt.Errorf("%w: member %d is a pet", ErrRefused, initID)
		}
		if !aliveMember(member) {
			return BattleSelection{}, fmt.Errorf("%w: member %d is not alive", ErrRefused, initID)
		}
		seen[initID] = true
		heroes = append(heroes, member)
	}
	var pet *MemberInfo
	if params.PetID != 0 {
		position, found := memberByInit(state.Members, params.PetID)
		if !found {
			return BattleSelection{}, fmt.Errorf("%w: pet %d", ErrRefused, params.PetID)
		}
		member := state.Members[position]
		if member.PartnerType != 2 && member.PartnerType != 3 {
			return BattleSelection{}, fmt.Errorf("%w: member %d is not a pet", ErrRefused, params.PetID)
		}
		if !aliveMember(member) {
			return BattleSelection{}, fmt.Errorf("%w: pet %d is not alive", ErrRefused, params.PetID)
		}
		if seen[member.InitID] {
			return BattleSelection{}, fmt.Errorf("%w: pet %d duplicate", ErrRefused, params.PetID)
		}
		pet = &member
	}
	return BattleSelection{FightID: dialog.ResultNum, Heroes: heroes, Pet: pet}, nil
}

// applyBattle applies the report's deaths to the selected members. A fighter
// the report marked dead (die_count >= 0) is sacrificed; survivors keep their
// event HP because the stock report carries no final HP (ZR section 4.3 leaves
// the HP carry UNKNOWN; the client only reads member_infos).
func applyBattle(state *State, selection BattleSelection, result BattleResult) {
	dead := make(map[int64]bool, len(result.Dead))
	for _, initID := range result.Dead {
		dead[initID] = true
	}
	for _, hero := range selection.Heroes {
		if !dead[hero.InitID] {
			continue
		}
		markDead(state, hero.InitID)
	}
	if selection.Pet != nil && dead[selection.Pet.InitID] {
		markDead(state, selection.Pet.InitID)
	}
}

func markDead(state *State, initID int64) {
	position, found := memberByInit(state.Members, initID)
	if !found {
		return
	}
	state.Members[position].Health = 2
	state.Members[position].HP = 0
}

// BattleHeroTemplate is the rented-hero TEMPLATE participant: the stock client
// renders an unowned hero as initUnCollected(table_id) at five stars and then
// formatNewHeros/renewHeroInfo equalizes it. The base skill vector is the
// client's {100,100,80,60,0,0}; the resolver transform adds SKILL_EXTRA and the
// awaken slots, so this object stays source-shaped.
func BattleHeroTemplate(member MemberInfo, star int64) map[string]any {
	return map[string]any{
		"player_id": int64(0), "partner_id": member.InitID, "table_id": member.TableID,
		"star": star, "lev": BattleLevel, "color": BattleColor,
		"skills":        []any{int64(100), int64(100), int64(80), int64(60), int64(0), int64(0)},
		"equips":        []any{int64(0), int64(1), int64(1), int64(1), int64(1), int64(1)},
		"fumos":         []any{int64(0), int64(0), int64(0), int64(0), int64(0), int64(0)},
		"practice_attr": []any{int64(0), int64(0), int64(0)},
		"skin_ids":      map[string]any{}, "current_skin_id": int64(0), "illusion_skin_id": int64(-1),
		"spirit_equip": []any{}, "spirit_item": []any{},
	}
}

// BattlePetTemplate is the rented-pet TEMPLATE participant. The stock client
// renders an unowned pet as initUnCollected(table_id) at five stars and then
// formatNewPets/renewPetInfo equalizes it; the base pet skill vector is
// {100,100,80,60,0}.
func BattlePetTemplate(member MemberInfo, star int64) map[string]any {
	return map[string]any{
		"player_id": int64(0), "pet_id": member.InitID, "table_id": member.TableID,
		"star": star, "lev": BattleLevel, "exp": int64(0), "color": BattleColor,
		"equips":   []any{int64(0), int64(1), int64(1)},
		"fumos":    []any{int64(0), int64(0), int64(0)},
		"birthday": int64(0), "is_born": int64(1),
		"practice_attr": []any{int64(0), int64(0), int64(0)}, "is_show": int64(1),
		"skills": []any{int64(100), int64(100), int64(80), int64(60), int64(0)},
	}
}
