package zhuge

import (
	"fmt"
	"math"

	cd "gxb.local/backend/v2/internal/domain/combat"
)

// Cost is the crystal/items one MID debits.
type Cost struct {
	Crystal int64      `json:"crystal,omitempty"`
	Items   []GiftItem `json:"items,omitempty"`
}

// Grant is one i5 line a transition awards.
type Grant struct {
	ItemID      int64
	Amount      int64
	ResourceKey string
}

// Result is one pure transition.
type Result struct {
	State           State
	Cost            Cost
	Grants          []Grant
	Reply           map[string]any
	Awards          []map[string]any
	HeroAwards      []HeroAward
	IsComplete      bool
	IsFirstComplete bool
}

// HeroLine maps one gift or dropbox item id to the hero it awards. Card is an
// acquisition card whose item count is the number of cards drawn; a non-card
// line names the hero table id itself (2199 gift 90009101).
type HeroLine struct {
	TableID int64
	Card    bool
}

// HeroAward is one hero the service materializes through the Character owner.
// AwardIndex is the reply award slot holding its placeholder row.
type HeroAward struct {
	TableID    int64
	Count      int64
	AwardIndex int
}

// ShopFacts is the roster and backpack snapshot the 2199 condition gates read.
type ShopFacts struct {
	Heroes map[int64]HeroFact
	Items  map[int64]int64
}

// HeroFact is one owned hero at its base zhuge partner id.
type HeroFact struct {
	BaseID   int64
	TableID  int64
	Star     int64
	Awakened bool
}

// PetFact is one owned pet at its base zhuge pet id.
type PetFact struct {
	BaseID  int64
	TableID int64
	Star    int64
}

// TeamFacts is the character-owner snapshot team selection re-validates.
type TeamFacts struct {
	Heroes map[int64]HeroFact
	Pets   map[int64]PetFact
	VIP    int64
}

// MemberStats returns the absolute max HP of a mode robot at level 100,
// red+1 and the requested star. initID is the base roster id; a different
// tableID means the awakened form (all six equip slots available).
type MemberStats func(tableID, initID, star int64, pet bool) (int64, error)

// TeamSelection is the 2176/2177 request shape.
type TeamSelection struct {
	PartnerIDs     []int64
	RentPartnerIDs []int64
	PetIDs         []int64
	RentPetIDs     []int64
}

const excludedPartner int64 = 10001144

// BuildTeam answers 2176: the first selection replaces the roster (15 girls
// and 3 pets), costs the ordered helper prices and recomputes leadership.
func BuildTeam(state State, catalog Catalog, selection TeamSelection, facts TeamFacts, stats MemberStats) (Result, error) {
	if state.Base.Status != 0 {
		return Result{}, fmt.Errorf("%w: the run already started", ErrRefused)
	}
	members, cost, extra, err := resolveTeam(catalog, selection, facts, stats)
	if err != nil {
		return Result{}, err
	}
	out := Clone(state)
	out.Members = members
	out.Base.ExtraPartnerNum = extra
	out.Base.CurPoint = 0
	out.Base.FightFail = 0
	return Result{State: out, Cost: cost, Reply: Details(out)}, nil
}

// ExtendTeam answers 2177: append up to extra_partner_num girls without
// touching the existing roster.
func ExtendTeam(state State, catalog Catalog, selection TeamSelection, facts TeamFacts, stats MemberStats) (Result, error) {
	if state.Base.Status != 0 {
		return Result{}, fmt.Errorf("%w: the run already started", ErrRefused)
	}
	if len(selection.PartnerIDs)+len(selection.RentPartnerIDs) == 0 {
		return Result{}, fmt.Errorf("%w: no extra partner", ErrInvalid)
	}
	existing := make(map[int64]bool, len(state.Members))
	for _, member := range state.Members {
		existing[member.InitID] = true
	}
	members, cost, extra, err := resolvePartners(catalog, selection.PartnerIDs, selection.RentPartnerIDs, facts, stats, existing)
	if err != nil {
		return Result{}, err
	}
	if int64(len(members)) > state.Base.ExtraPartnerNum {
		return Result{}, fmt.Errorf("%w: extra partner capacity %d", ErrRefused, state.Base.ExtraPartnerNum)
	}
	_ = extra
	out := Clone(state)
	out.Members = append(out.Members, members...)
	out.Base.ExtraPartnerNum -= int64(len(members))
	return Result{State: out, Cost: cost, Reply: Details(out)}, nil
}

func resolveTeam(catalog Catalog, selection TeamSelection, facts TeamFacts, stats MemberStats) ([]MemberInfo, Cost, int64, error) {
	seen := map[int64]bool{}
	members, cost, extra, err := resolvePartners(catalog, selection.PartnerIDs, selection.RentPartnerIDs, facts, stats, seen)
	if err != nil {
		return nil, Cost{}, 0, err
	}
	if len(members) > PartnerMax {
		return nil, Cost{}, 0, fmt.Errorf("%w: %d partners", ErrRefused, len(members))
	}
	pets, petCost, _, err := resolvePets(catalog, selection.PetIDs, selection.RentPetIDs, facts, stats, seen)
	if err != nil {
		return nil, Cost{}, 0, err
	}
	if len(pets) > PetMax {
		return nil, Cost{}, 0, fmt.Errorf("%w: %d pets", ErrRefused, len(pets))
	}
	cost.Crystal += petCost.Crystal
	cost.Items = append(cost.Items, petCost.Items...)
	return append(members, pets...), cost, extra, nil
}

func resolvePartners(catalog Catalog, selfIDs, rentIDs []int64, facts TeamFacts, stats MemberStats, seen map[int64]bool) ([]MemberInfo, Cost, int64, error) {
	if int64(len(selfIDs)+len(rentIDs)) > PartnerMax {
		return nil, Cost{}, 0, fmt.Errorf("%w: partner count", ErrRefused)
	}
	costs, err := catalog.MiscPipes("zhuge_forest_helper_cost")
	if err != nil {
		return nil, Cost{}, 0, ErrUnavailable
	}
	out := make([]MemberInfo, 0, len(selfIDs)+len(rentIDs))
	cost := Cost{}
	extra := int64(0)
	rentCount := 0
	add := func(id int64, rented bool) error {
		partner, present := catalog.PartnerByID(id)
		if !present {
			return fmt.Errorf("%w: partner %d", ErrRefused, id)
		}
		if partner.ID == excludedPartner || partner.AwakenID == excludedPartner {
			return fmt.Errorf("%w: partner %d excluded", ErrRefused, id)
		}
		if seen[partner.ID] {
			return fmt.Errorf("%w: partner %d duplicate", ErrRefused, id)
		}
		fact, owned := facts.Heroes[partner.ID]
		partnerType := int64(0)
		if rented {
			if owned {
				return fmt.Errorf("%w: partner %d is owned", ErrRefused, id)
			}
			if partner.SX && facts.VIP < 9 {
				return fmt.Errorf("%w: SX rent requires VIP 9", ErrRefused)
			}
			if rentCount >= len(costs) {
				return fmt.Errorf("%w: helper price %d", ErrRefused, rentCount)
			}
			cost.Crystal += costs[rentCount]
			rentCount++
			partnerType = 1
		} else {
			if !owned {
				return fmt.Errorf("%w: partner %d is not owned", ErrRefused, id)
			}
		}
		tableID, star := partner.ID, int64(5)
		if !rented {
			tableID, star = fact.TableID, fact.Star
		}
		maxHP, err := stats(tableID, partner.ID, star, false)
		if err != nil || maxHP <= 0 {
			return fmt.Errorf("%w: partner %d stats", ErrUnavailable, id)
		}
		out = append(out, MemberInfo{TableID: tableID, InitID: partner.ID, HP: maxHP, MaxHP: maxHP, Health: 0, MP: 0, PartnerType: partnerType})
		seen[partner.ID] = true
		if skill, present := catalog.PartnerSkill(partner.ID); present && skill.Type == 1 {
			extra += skill.Num
		}
		return nil
	}
	for _, id := range selfIDs {
		if err := add(id, false); err != nil {
			return nil, Cost{}, 0, err
		}
	}
	for _, id := range rentIDs {
		if err := add(id, true); err != nil {
			return nil, Cost{}, 0, err
		}
	}
	return out, cost, extra, nil
}

func resolvePets(catalog Catalog, selfIDs, rentIDs []int64, facts TeamFacts, stats MemberStats, seen map[int64]bool) ([]MemberInfo, Cost, int64, error) {
	costs, err := catalog.MiscPipes("zhuge_forest_helper_pet_cost")
	if err != nil {
		return nil, Cost{}, 0, ErrUnavailable
	}
	out := make([]MemberInfo, 0, len(selfIDs)+len(rentIDs))
	cost := Cost{}
	rentCount := 0
	add := func(id int64, rented bool) error {
		pet, present := catalog.PetByID(id)
		if !present {
			return fmt.Errorf("%w: pet %d", ErrRefused, id)
		}
		if seen[pet.ID] {
			return fmt.Errorf("%w: pet %d duplicate", ErrRefused, id)
		}
		fact, owned := facts.Pets[pet.ID]
		partnerType := int64(2)
		tableID, star := pet.ID, int64(5)
		if rented {
			if owned {
				return fmt.Errorf("%w: pet %d is owned", ErrRefused, id)
			}
			if rentCount >= len(costs) {
				return fmt.Errorf("%w: pet helper price %d", ErrRefused, rentCount)
			}
			cost.Crystal += costs[rentCount]
			rentCount++
			partnerType = 3
		} else {
			if !owned {
				return fmt.Errorf("%w: pet %d is not owned", ErrRefused, id)
			}
			tableID, star = fact.TableID, fact.Star
		}
		maxHP, err := stats(tableID, pet.ID, star, true)
		if err != nil || maxHP <= 0 {
			return fmt.Errorf("%w: pet %d stats", ErrUnavailable, id)
		}
		out = append(out, MemberInfo{TableID: tableID, InitID: pet.ID, HP: maxHP, MaxHP: maxHP, Health: 0, MP: 0, PartnerType: partnerType})
		seen[pet.ID] = true
		return nil
	}
	for _, id := range selfIDs {
		if err := add(id, false); err != nil {
			return nil, Cost{}, 0, err
		}
	}
	for _, id := range rentIDs {
		if err := add(id, true); err != nil {
			return nil, Cost{}, 0, err
		}
	}
	return out, cost, 0, nil
}

// ResetAdventure answers 2182: a fresh run with 30 stamina, a new 40-block
// map and an empty roster; the ever-passed flag persists.
func ResetAdventure(state State, catalog Catalog, stream *cd.Stream) (Result, error) {
	if stream == nil {
		return Result{}, ErrUnavailable
	}
	gameMap, err := GenerateMap(catalog, stream)
	if err != nil {
		return Result{}, err
	}
	out := Clone(state)
	out.Members = []MemberInfo{}
	out.Map = gameMap
	out.Base.CurEnergy = MaxEnergy
	out.Base.CurPoint = 0
	out.Base.PassCount = 0
	out.Base.BlockNum = BlockCount
	out.Base.CurCost = 0
	out.Base.Status = 0
	out.Base.ExtraPartnerNum = 0
	out.Base.FightFail = 0
	out.SkillEffect = 0
	return Result{State: out, Reply: Details(out)}, nil
}

// GenerateMap builds two 5x4 pages of 20 cells. A road area carries a
// zhuge_block_point.point cost (1..7, .rate weights); an event area carries a
// zhuge_maze_event id (drawn by .rate) and point 0, which is the client's own
// object state (ZhugeNewAdventureWindow.lua:238-267 draws the icon only for
// point==0; :529-575 opens the event for is_passed==0 point==0 event_id>0). The
// event positions are drawn per map from the operation stream, so two players
// or two runs are not the same layout (the map is deterministic for a replay
// because the receipt returns the first answer). The event id is the fog the
// wire hides until explored (Details). No table names a fixed position or a
// per-map event count, so the count keeps the shipped one-in-five density.
func GenerateMap(catalog Catalog, stream *cd.Stream) (MapInfo, error) {
	if stream == nil || len(catalog.Block.Points) != 7 {
		return MapInfo{}, ErrUnavailable
	}
	totalRate := int64(0)
	for _, rate := range catalog.Block.Rates {
		totalRate += rate
	}
	if totalRate <= 0 {
		return MapInfo{}, ErrUnavailable
	}
	eventRate := int64(0)
	for _, event := range catalog.MazeEvents {
		eventRate += event.Rate
	}
	if eventRate <= 0 {
		return MapInfo{}, ErrUnavailable
	}
	points := make([]MapPoint, BlockCount+1)
	for page := 0; page < BlockCount/PageCells; page++ {
		eventCells := eventCellsForPage(stream)
		for cell := 0; cell < PageCells; cell++ {
			index := page*PageCells + cell + 1
			point := MapPoint{X: int64(cell/MapColumns + 1), Y: int64(cell%MapColumns + 1)}
			if eventCells[cell] {
				roll := int64(stream.Uniform(uint64(eventRate)))
				chosen := catalog.MazeEvents[len(catalog.MazeEvents)-1]
				for _, event := range catalog.MazeEvents {
					if roll < event.Rate {
						chosen = event
						break
					}
					roll -= event.Rate
				}
				point.EventID = chosen.ID
			} else {
				rolled, err := blockPoint(catalog.Block, int64(stream.Uniform(uint64(totalRate))))
				if err != nil {
					return MapInfo{}, err
				}
				point.Point = rolled
			}
			points[index] = point
		}
	}
	info := MapInfo{Points: points}
	setPage(&info, 0)
	return info, nil
}

// eventCellsForPage draws which cells of one 5x4 page carry a maze event. A
// Fisher-Yates shuffle over the page keeps the shipped one-in-five density but
// makes the positions unpredictable; it consumes PageCells-1 stream draws.
func eventCellsForPage(stream *cd.Stream) [PageCells]bool {
	const eventsPerPage = PageCells / 5
	order := make([]int, PageCells)
	for cell := range order {
		order[cell] = cell
	}
	for cell := len(order) - 1; cell > 0; cell-- {
		swap := int(stream.Uniform(uint64(cell + 1)))
		order[cell], order[swap] = order[swap], order[cell]
	}
	var eventCells [PageCells]bool
	for _, cell := range order[:eventsPerPage] {
		eventCells[cell] = true
	}
	return eventCells
}

func blockPoint(block Block, roll int64) (int64, error) {
	for index, rate := range block.Rates {
		if roll < rate {
			return block.Points[index], nil
		}
		roll -= rate
	}
	return 0, ErrUnavailable
}

func setPage(info *MapInfo, page int) {
	rows := make([][]int64, MapRows)
	for x := 0; x < MapRows; x++ {
		rows[x] = make([]int64, MapColumns)
		for y := 0; y < MapColumns; y++ {
			rows[x][y] = int64(page*PageCells + x*MapColumns + y + 1)
		}
	}
	info.Map = rows
}

func mapPage(state State) int {
	if len(state.Map.Map) == 0 || len(state.Map.Map[0]) == 0 {
		return 0
	}
	return int((state.Map.Map[0][0] - 1) / PageCells)
}

func onPage(state State, index int64) bool {
	if index <= 0 || index > BlockCount || len(state.Map.Map) == 0 {
		return false
	}
	page := mapPage(state)
	return index > int64(page*PageCells) && index <= int64((page+1)*PageCells)
}

func pointAt(state State, index int64) (MapPoint, bool) {
	if index <= 0 || index > BlockCount || len(state.Map.Points) != BlockCount+1 {
		return MapPoint{}, false
	}
	return state.Map.Points[index], true
}

// Move answers 2181. The first entry to an area costs point+1 stamina; an
// already searched event area costs only its point. The first action of a day
// spends the free entry or 500 diamonds.
func Move(state State, catalog Catalog, index int64, stream *cd.Stream) (Result, error) {
	if stream == nil {
		return Result{}, ErrUnavailable
	}
	if len(state.Members) == 0 || !teamAlive(state.Members) {
		return Result{}, fmt.Errorf("%w: no living team", ErrRefused)
	}
	point, present := pointAt(state, index)
	if !present || !onPage(state, index) {
		return Result{}, fmt.Errorf("%w: area %d", ErrRefused, index)
	}
	if state.Base.CurPoint == index {
		// The current area is projected at zero cost (Details), so the stock
		// window disables it (ZhugeNewAdventureWindow.lua:307-311). A resend is
		// a no-op answer, not a refusal the player sees as "Not Available".
		return Result{State: state, Reply: adventureReply(state, false, false)}, nil
	}
	if state.Base.CurPoint != 0 {
		current, ok := pointAt(state, state.Base.CurPoint)
		if !ok || !onPage(state, state.Base.CurPoint) {
			return Result{}, fmt.Errorf("%w: current area", ErrRefused)
		}
		if math.Abs(float64(current.X-point.X))+math.Abs(float64(current.Y-point.Y)) > 1 {
			return Result{}, fmt.Errorf("%w: area %d is not adjacent", ErrRefused, index)
		}
	}
	if point.IsPassed == 1 && point.Point == 0 {
		// Walking back over a cleared maze event is free: the window lets the
		// team step on it again (ZhugeNewAdventureWindow.lua:556-575) and
		// checkCanTouch charges point 0 (:451-477).
		out := Clone(state)
		out.Base.CurPoint = index
		return Result{State: out, Reply: adventureReply(out, false, false)}, nil
	}
	if state.Base.CurEnergy <= 0 {
		return Result{}, fmt.Errorf("%w: no stamina", ErrRefused)
	}
	if point.IsSearched == 1 && state.Base.CurEnergy < point.Point {
		return Result{}, fmt.Errorf("%w: not enough stamina", ErrRefused)
	}
	out := Clone(state)
	stamina := point.Point
	if point.IsSearched == 0 {
		stamina++
	}
	out.Base.CurEnergy -= stamina
	if out.Base.CurEnergy < 0 {
		out.Base.CurEnergy = 0
	}
	out.Base.CurCost += stamina
	cost := Cost{}
	if out.Base.Status == 0 {
		if out.Base.FreeTimes > 0 {
			out.Base.FreeTimes--
		} else {
			price, err := catalog.MiscInt("zhuge_forest_cost")
			if err != nil {
				return Result{}, ErrUnavailable
			}
			cost.Crystal += price
		}
	}
	out.Base.Status = 1
	out.Base.CurPoint = index
	out.Map.Points[index].IsSearched = 1
	complete := false
	first := false
	if point.EventID == 0 {
		// A road area passes on entry; an event area stays open until 2198
		// resolves its dialog (ZhugeNewAdventureWindow.lua:529-575 only opens
		// the event window while is_passed is 0).
		complete, first = passArea(&out)
	}
	return Result{State: out, Cost: cost, Reply: adventureReply(out, complete, first), IsComplete: complete, IsFirstComplete: first}, nil
}

func adventureReply(state State, complete, first bool) map[string]any {
	reply := map[string]any{
		"map_info":          Details(state)["map_info"],
		"base_info":         BaseObject(state),
		"member_infos":      Details(state)["member_infos"],
		"skill_effect":      state.SkillEffect,
		"is_complete":       boolInt(complete),
		"is_first_complete": boolInt(first),
		// The client's enemy-event reader takes this field on every 2181
		// reply (ZhugeAdventureWindow.lua:656); L1 serves no battle, so it is empty.
		"battle_report": "",
		"awards":        []any{},
	}
	return reply
}

func boolInt(value bool) int64 {
	if value {
		return 1
	}
	return 0
}

// passArea marks the current area passed and advances the page or completes
// the run when its block count is reached.
func passArea(state *State) (bool, bool) {
	index := state.Base.CurPoint
	if point, present := pointAt(*state, index); present && point.IsPassed == 0 {
		state.Map.Points[index].IsPassed = 1
		state.Base.PassCount++
	}
	page := mapPage(*state)
	passed := int64(0)
	for offset := 0; offset < PageCells; offset++ {
		point := state.Map.Points[page*PageCells+offset+1]
		if point.IsPassed == 1 {
			passed++
		}
	}
	if passed >= PageCells {
		if page == 0 {
			setPage(&state.Map, 1)
			state.Base.CurPoint = 0
			return false, false
		}
		return finishRun(state)
	}
	return false, false
}

func finishRun(state *State) (bool, bool) {
	first := state.Base.IsPassed == 0
	state.Base.PassCount = BlockCount
	state.Base.CurPoint = 0
	state.Base.Status = 1
	if first {
		state.Base.IsPassed = 1
	}
	if state.Base.LeastUseCost == 0 || state.Base.CurCost < state.Base.LeastUseCost {
		state.Base.LeastUseCost = state.Base.CurCost
	}
	state.Base.SkinLeastUseCost = state.Base.LeastUseCost
	state.Members = []MemberInfo{}
	return true, first
}

func teamAlive(members []MemberInfo) bool {
	for _, member := range members {
		if member.PartnerType != 2 && member.PartnerType != 3 && member.HP > 0 {
			return true
		}
	}
	return false
}

func memberByInit(members []MemberInfo, initID int64) (int, bool) {
	for index, member := range members {
		if member.InitID == initID {
			return index, true
		}
	}
	return 0, false
}

func aliveMember(member MemberInfo) bool { return member.Health != 2 && member.HP > 0 }

// SelectDialog answers 2197: the chosen dialog must be one of the event's pair.
func SelectDialog(state State, catalog Catalog, eventID, dialogID, index int64) (Result, error) {
	point, present := pointAt(state, index)
	if !present || point.EventID == 0 || point.EventID != eventID || !onPage(state, index) {
		return Result{}, fmt.Errorf("%w: event %d at %d", ErrRefused, eventID, index)
	}
	event, found := catalog.MazeEvent(eventID)
	if !found {
		return Result{}, fmt.Errorf("%w: event %d", ErrUnavailable, eventID)
	}
	valid := false
	for _, candidate := range event.Dialogs {
		if candidate == dialogID {
			valid = true
		}
	}
	if !valid {
		return Result{}, fmt.Errorf("%w: dialog %d", ErrRefused, dialogID)
	}
	if point.DialogID != 0 && point.DialogID != dialogID {
		return Result{}, fmt.Errorf("%w: dialog already chosen", ErrRefused)
	}
	out := Clone(state)
	out.Map.Points[index].DialogID = dialogID
	return Result{State: out, Reply: map[string]any{"map_info": Details(out)["map_info"], "base_info": BaseObject(out)}}, nil
}

// EndDialogParams is the 2198 params object.
type EndDialogParams struct {
	PartnerID int64
	OpenIndex int64
	Team      []int64
	PetID     int64
}

// EndDialog answers 2198 for result types 1-6 and 8; type 7 (server battle)
// refuses until the L3 leaf merges.
func EndDialog(state State, catalog Catalog, eventID, dialogID, index int64, params EndDialogParams, battle *BattleResult, stream *cd.Stream, now int64) (Result, error) {
	if stream == nil {
		return Result{}, ErrUnavailable
	}
	point, present := pointAt(state, index)
	if !present || point.EventID == 0 || point.EventID != eventID || !onPage(state, index) {
		return Result{}, fmt.Errorf("%w: event %d at %d", ErrRefused, eventID, index)
	}
	if point.DialogID != dialogID {
		return Result{}, fmt.Errorf("%w: dialog %d is not current", ErrRefused, dialogID)
	}
	dialog, found := catalog.Dialog(dialogID)
	if !found {
		return Result{}, fmt.Errorf("%w: dialog %d", ErrUnavailable, dialogID)
	}
	out := Clone(state)
	out.SkillEffect = 0
	if len(dialog.Next) > 0 && dialog.Next[0] != -1 {
		chosen, err := weightedChoice(dialog.Next, dialog.CoinRates, stream)
		if err != nil {
			return Result{}, err
		}
		out.Map.Points[index].DialogID = chosen
		return Result{State: out, Reply: adventureReply(out, false, false)}, nil
	}
	reply := Result{State: out}
	battleReport := ""
	switch dialog.ResultType {
	case 0:
		// A branch row that ended at -1 resolves with no effect.
	case 1:
		if err := reborn(&out, params.PartnerID); err != nil {
			return Result{}, err
		}
		out.SkillEffect = skillEffect(out.Members, catalog, dialog.SkillType)
	case 2:
		if err := killOne(&out, catalog, params.PartnerID, stream); err != nil {
			return Result{}, err
		}
		out.SkillEffect = skillEffect(out.Members, catalog, dialog.SkillType)
	case 3:
		out.SkillEffect = skillEffect(out.Members, catalog, dialog.SkillType)
		if err := reHP(&out, catalog, dialog.ResultType, dialog.ResultNum, stream); err != nil {
			return Result{}, err
		}
	case 4:
		grants, awards, err := awardGift(catalog, dialog.ResultNum, stream)
		if err != nil {
			return Result{}, err
		}
		reply.Grants = grants
		reply.Awards = awards
		reply.State = out
	case 5:
		position, found := memberByInit(out.Members, params.PartnerID)
		if !found || !aliveMember(out.Members[position]) {
			return Result{}, fmt.Errorf("%w: buff target %d", ErrRefused, params.PartnerID)
		}
		out.Buffs = append(out.Buffs, MemberBuff{PartnerInitID: params.PartnerID, BuffID: dialog.ResultNum})
		out.SkillEffect = skillEffect(out.Members, catalog, dialog.SkillType)
	case 6:
		out.Base.CurEnergy += dialog.ResultNum
		if out.Base.CurEnergy < 0 {
			out.Base.CurEnergy = 0
		}
		if out.Base.CurEnergy > MaxEnergy {
			out.Base.CurEnergy = MaxEnergy
		}
		out.SkillEffect = skillEffect(out.Members, catalog, dialog.SkillType)
	case 7:
		if battle == nil {
			return Result{}, fmt.Errorf("%w: battle result", ErrUnavailable)
		}
		selection, err := SelectBattleTeam(state, catalog, eventID, dialogID, index, params)
		if err != nil {
			return Result{}, err
		}
		if selection.FightID != dialog.ResultNum {
			return Result{}, ErrUnavailable
		}
		applyBattle(&out, selection, *battle)
		if battle.Star <= 0 {
			out.Base.FightFail = 1
			reply.State = out
			reply.Reply = adventureReply(out, false, false)
			reply.Reply["battle_report"] = battle.Report
			return reply, nil
		}
		out.Base.FightFail = 0
		battleReport = battle.Report
	case 8:
		if params.OpenIndex <= 0 || params.OpenIndex == index || !onPage(out, params.OpenIndex) {
			return Result{}, fmt.Errorf("%w: open index %d", ErrRefused, params.OpenIndex)
		}
		opened := out.Map.Points[params.OpenIndex]
		if opened.IsPassed == 1 {
			return Result{}, fmt.Errorf("%w: open index %d already passed", ErrRefused, params.OpenIndex)
		}
		out.Map.Points[params.OpenIndex].IsPassed = 1
		out.Map.Points[params.OpenIndex].IsSearched = 1
		out.Base.PassCount++
	default:
		return Result{}, fmt.Errorf("%w: result type %d", ErrInvalid, dialog.ResultType)
	}
	// The area is cleared: point 0 is the client's "no cost to walk back in"
	// state (ZhugeNewAdventureWindow.lua:556-575 takes the free branch) and the
	// cleared event keeps its icon and mask (:238-267).
	out.Map.Points[index].IsPassed = 1
	out.Map.Points[index].Point = 0
	out.Base.PassCount++
	complete, first := completionAfterPass(&out)
	for _, award := range reply.Awards {
		itemID, _ := award["table_id"].(int64)
		itemNum, _ := award["item_num"].(int64)
		appendLog(&out, itemID, itemNum, now)
	}
	reply.State = out
	reply.IsComplete = complete
	reply.IsFirstComplete = first
	reply.Reply = adventureReply(out, complete, first)
	if reply.Awards != nil {
		reply.Reply["awards"] = reply.Awards
	}
	if battleReport != "" {
		reply.Reply["battle_report"] = battleReport
	}
	return reply, nil
}

func completionAfterPass(state *State) (bool, bool) {
	page := mapPage(*state)
	passed := int64(0)
	for offset := 0; offset < PageCells; offset++ {
		if state.Map.Points[page*PageCells+offset+1].IsPassed == 1 {
			passed++
		}
	}
	if passed >= PageCells {
		if page == 0 {
			setPage(&state.Map, 1)
			state.Base.CurPoint = 0
			return false, false
		}
		return finishRun(state)
	}
	return false, false
}

func reborn(state *State, initID int64) error {
	position, found := memberByInit(state.Members, initID)
	if !found || state.Members[position].Health != 2 {
		return fmt.Errorf("%w: reborn target %d", ErrRefused, initID)
	}
	state.Members[position].Health = 1
	state.Members[position].HP = state.Members[position].MaxHP
	return nil
}

func killOne(state *State, catalog Catalog, initID int64, stream *cd.Stream) error {
	position, found := memberByInit(state.Members, initID)
	if !found || !aliveMember(state.Members[position]) {
		return fmt.Errorf("%w: sacrifice target %d", ErrRefused, initID)
	}
	if skill, present := catalog.PartnerSkill(state.Members[position].InitID); present && skill.Type == 2 {
		if int64(stream.Uniform(100)) < skill.Num {
			return nil
		}
	}
	state.Members[position].Health = 2
	state.Members[position].HP = 0
	return nil
}

func reHP(state *State, catalog Catalog, resultType, percent int64, stream *cd.Stream) error {
	_ = resultType
	if percent < 0 && evasion(state.Members, catalog, stream) {
		return nil
	}
	for index := range state.Members {
		member := &state.Members[index]
		if member.Health == 2 {
			continue
		}
		delta := member.MaxHP * percent / 100
		member.HP += delta
		if member.HP < 0 {
			member.HP = 0
		}
		if member.HP > member.MaxHP {
			member.HP = member.MaxHP
		}
		if member.HP == 0 {
			member.Health = 2
		}
	}
	return nil
}

func evasion(members []MemberInfo, catalog Catalog, stream *cd.Stream) bool {
	for _, member := range members {
		if !aliveMember(member) {
			continue
		}
		if skill, present := catalog.PartnerSkill(member.InitID); present && skill.Type == 3 {
			if int64(stream.Uniform(100)) < skill.Num {
				return true
			}
		}
	}
	return false
}

func skillEffect(members []MemberInfo, catalog Catalog, skillType int64) int64 {
	if skillType <= 0 {
		return 0
	}
	for _, member := range members {
		if !aliveMember(member) {
			continue
		}
		if skill, present := catalog.PartnerSkill(member.InitID); present && skill.Type == skillType {
			return 1
		}
	}
	return 0
}

func weightedChoice(ids, rates []int64, stream *cd.Stream) (int64, error) {
	if len(ids) != len(rates) || len(ids) == 0 {
		return 0, ErrUnavailable
	}
	total := int64(0)
	for _, rate := range rates {
		if rate <= 0 {
			return 0, ErrUnavailable
		}
		total += rate
	}
	roll := int64(stream.Uniform(uint64(total)))
	for index, rate := range rates {
		if roll < rate {
			return ids[index], nil
		}
		roll -= rate
	}
	return 0, ErrUnavailable
}

func awardGift(catalog Catalog, giftID int64, stream *cd.Stream) ([]Grant, []map[string]any, error) {
	gift, present := catalog.Gift(giftID)
	if !present {
		return nil, nil, fmt.Errorf("%w: gift %d", ErrUnavailable, giftID)
	}
	if gift.Drops != 0 {
		rows, present := catalog.Dropbox(gift.Drops)
		if !present {
			return nil, nil, fmt.Errorf("%w: dropbox %d", ErrUnavailable, gift.Drops)
		}
		total := int64(0)
		for _, row := range rows {
			total += row.Rate
		}
		roll := int64(stream.Uniform(uint64(total)))
		for _, row := range rows {
			if roll < row.Rate {
				awards := []map[string]any{{"table_id": row.ItemID, "item_num": row.ItemNum, "is_partner": false, "to_stone": false}}
				return []Grant{{ItemID: row.ItemID, Amount: row.ItemNum}}, awards, nil
			}
			roll -= row.Rate
		}
		return nil, nil, ErrUnavailable
	}
	grants := make([]Grant, 0, len(gift.Items))
	awards := make([]map[string]any, 0, len(gift.Items))
	for _, item := range gift.Items {
		if item.ItemID <= 0 || item.ItemNum <= 0 {
			continue
		}
		grants = append(grants, Grant{ItemID: item.ItemID, Amount: item.ItemNum})
		awards = append(awards, map[string]any{"table_id": item.ItemID, "item_num": item.ItemNum, "is_partner": false, "to_stone": false})
	}
	return grants, awards, nil
}

// RecoverEnergy answers 2196: picnic boxes first, else 300 crystal per unit.
func RecoverEnergy(state State, catalog Catalog, recoverType, num, boxes int64) (Result, error) {
	if num <= 0 || (recoverType != 1 && recoverType != 2) || (recoverType == 1 && num != 1) {
		return Result{}, fmt.Errorf("%w: recovery %d/%d", ErrInvalid, recoverType, num)
	}
	if state.Base.CurEnergy >= MaxEnergy {
		return Result{}, fmt.Errorf("%w: stamina is full", ErrRefused)
	}
	price, err := catalog.MiscInt("zhuge_recover_energy_cost")
	if err != nil {
		return Result{}, ErrUnavailable
	}
	units, err := catalog.MiscInt("zhuge_recover_energy")
	if err != nil {
		return Result{}, ErrUnavailable
	}
	out := Clone(state)
	cost := Cost{}
	costType := int64(0)
	if boxes >= num {
		cost.Items = append(cost.Items, GiftItem{ItemID: RecoverItem, ItemNum: num})
	} else {
		cost.Crystal = price * num
		costType = 2
	}
	out.Base.CurEnergy += units * num
	if out.Base.CurEnergy > MaxEnergy {
		out.Base.CurEnergy = MaxEnergy
	}
	return Result{State: out, Cost: cost, Reply: map[string]any{"base_info": BaseObject(out), "cost_type": costType}}, nil
}

// Spy answers 2201: charge the stepwise crystal sum and lower least_use_cost.
func Spy(state State, catalog Catalog, goal int64) (Result, error) {
	current := state.Base.LeastUseCost
	if current == 0 {
		return Result{}, fmt.Errorf("%w: spy is locked", ErrRefused)
	}
	valid := false
	for _, row := range catalog.SweepCosts {
		if row.Range == goal {
			valid = true
		}
	}
	if !valid || goal >= current {
		return Result{}, fmt.Errorf("%w: spy goal %d", ErrRefused, goal)
	}
	cost, err := catalog.SpyCost(current, goal)
	if err != nil || cost <= 0 {
		return Result{}, fmt.Errorf("%w: spy cost", ErrUnavailable)
	}
	out := Clone(state)
	out.Base.LeastUseCost = goal
	out.Base.SkinLeastUseCost = goal
	return Result{State: out, Cost: Cost{Crystal: cost}, Reply: map[string]any{"base_info": BaseObject(out)}}, nil
}

// Skip answers 2203: 1500 diamonds and the 150-stamina grade complete the run.
func Skip(state State, catalog Catalog) (Result, error) {
	crystal, err := catalog.MiscInt("activity_zhuge_skip_1")
	if err != nil {
		return Result{}, ErrUnavailable
	}
	grade, err := catalog.MiscInt("activity_zhuge_skip_2")
	if err != nil {
		return Result{}, ErrUnavailable
	}
	out := Clone(state)
	cost := Cost{Crystal: crystal}
	out.Base.CurEnergy = 0
	out.Base.CurCost += grade
	out.Base.Status = 1
	// A fresh player can reach skip without a generated map; the run still completes.
	for index := 1; index <= BlockCount && index < len(out.Map.Points); index++ {
		out.Map.Points[index].IsPassed = 1
	}
	if out.Base.LeastUseCost == 0 || grade < out.Base.LeastUseCost {
		out.Base.LeastUseCost = grade
	}
	out.Base.SkinLeastUseCost = out.Base.LeastUseCost
	complete, first := finishRun(&out)
	complete = true
	return Result{State: out, Cost: cost, Reply: adventureReply(out, complete, first), IsComplete: true, IsFirstComplete: first}, nil
}

// RandomTasks answers 2184: one weighted type 1 and type 2 note.
func RandomTasks(state State, catalog Catalog, stream *cd.Stream) (Result, error) {
	if stream == nil {
		return Result{}, ErrUnavailable
	}
	out := Clone(state)
	if out.Note.BlackTask == 0 {
		chosen, err := weightedNote(catalog, 1, stream)
		if err != nil {
			return Result{}, err
		}
		out.Note.BlackTask = chosen
	}
	if out.Note.WhiteTask == 0 {
		chosen, err := weightedNote(catalog, 2, stream)
		if err != nil {
			return Result{}, err
		}
		out.Note.WhiteTask = chosen
	}
	return Result{State: out, Reply: NoteObject(out.Note)}, nil
}

func weightedNote(catalog Catalog, noteType int64, stream *cd.Stream) (int64, error) {
	total := int64(0)
	for _, note := range catalog.Notes {
		if note.Type == noteType {
			total += note.Rate
		}
	}
	if total <= 0 {
		return 0, ErrUnavailable
	}
	roll := int64(stream.Uniform(uint64(total)))
	for _, note := range catalog.Notes {
		if note.Type != noteType {
			continue
		}
		if roll < note.Rate {
			return note.ID, nil
		}
		roll -= note.Rate
	}
	return 0, ErrUnavailable
}

// SelectTask answers 2185.
func SelectTask(state State, catalog Catalog, selected int64) (Result, error) {
	if selected != state.Note.BlackTask && selected != state.Note.WhiteTask {
		return Result{}, fmt.Errorf("%w: task %d", ErrRefused, selected)
	}
	out := Clone(state)
	out.Note.CurSelect = selected
	return Result{State: out, Reply: NoteObject(out.Note)}, nil
}

// ClaimNotebook answers the 1109 arm of MID 231: the daily notebooks must all
// meet the day's requirements and the claim pays 10 x Cube Material.
func ClaimNotebook(state State, catalog Catalog) (Result, error) {
	if state.Base.IsAwarded != 0 {
		return Result{}, fmt.Errorf("%w: already claimed today", ErrRefused)
	}
	day := state.Base.DayCount
	if day < 1 || day > DefaultDays {
		return Result{}, fmt.Errorf("%w: day %d", ErrRefused, day)
	}
	for _, mission := range catalog.NoteMissions {
		requirement := mission.Req[day-1]
		if requirement <= 0 {
			continue
		}
		if mission.ID < 1 || mission.ID > int64(len(state.Base.Missions)) {
			return Result{}, ErrUnavailable
		}
		if state.Base.Missions[mission.ID-1] < requirement {
			return Result{}, fmt.Errorf("%w: mission %d is not complete", ErrRefused, mission.ID)
		}
	}
	out := Clone(state)
	out.Base.IsAwarded = 1
	awards := []map[string]any{{"table_id": int64(NotebookItem), "item_num": int64(NotebookNum), "is_partner": false, "to_stone": false}}
	return Result{State: out, Grants: []Grant{{ItemID: NotebookItem, Amount: NotebookNum}}, Reply: map[string]any{"awards": awards}, Awards: awards}, nil
}

// ChangeSummonType answers 2202.
func ChangeSummonType(state State, catalog Catalog, summonType int64) (Result, error) {
	if summonType != 26 && summonType != 32 {
		return Result{}, fmt.Errorf("%w: summon type %d", ErrInvalid, summonType)
	}
	out := Clone(state)
	out.Base.SummonType = summonType
	return Result{State: out, Reply: BaseObject(out)}, nil
}

// LegacyBase answers 2179/2195 with the current base_info.
func LegacyBase(state State) (Result, error) {
	return Result{State: state, Reply: BaseObject(state)}, nil
}

// LegacyBoss answers 2194 with the bare boss_info.
func LegacyBoss(state State) (Result, error) {
	return Result{State: state, Reply: BossObject(state)}, nil
}

// RefuseLegacy is 2180/2189/2190: no live caller and the old tables are gone.
func RefuseLegacy(mid int64) (Result, error) {
	return Result{}, fmt.Errorf("%w: legacy MID %d", ErrRefused, mid)
}

// LogGrant appends one item grant the service's hero owner produced.
func (state *State) LogGrant(itemID, itemNum, at int64) {
	appendLog(state, itemID, itemNum, at)
}

func appendLog(state *State, itemID, itemNum, at int64) {
	if itemID <= 0 || itemNum <= 0 {
		return
	}
	state.ItemLog = append(state.ItemLog, ItemLog{ItemID: itemID, ItemNum: itemNum, At: at})
	if len(state.ItemLog) > ItemLogCap {
		state.ItemLog = state.ItemLog[len(state.ItemLog)-ItemLogCap:]
	}
}
