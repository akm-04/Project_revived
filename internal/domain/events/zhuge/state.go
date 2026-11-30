// Package zhuge applies the event 1109 (KongMing's Forest) child rules of
// I11A_EVENT_ZHUGE_V1 in pure transitions: state, costs, grants and reply
// shapes, with no I/O and no clock.
package zhuge

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"gxb.local/backend/v2/internal/domain/identity"
	eventzhuge "gxb.local/backend/v2/internal/foundation/eventzhuge"
)

// Catalogue constants and row shapes are the foundation eventzhuge package so
// the content compiler and this domain share one typed shape.
const (
	ContractID    = eventzhuge.ContractID
	PolicyID      = eventzhuge.PolicyID
	PolicyVersion = eventzhuge.PolicyVersion

	ActivityID       = eventzhuge.ActivityID
	DefaultDays      = eventzhuge.DefaultDays
	LevelRequirement = eventzhuge.LevelRequirement

	PartnerRows     = eventzhuge.PartnerRows
	PetRows         = eventzhuge.PetRows
	MazeEventRows   = eventzhuge.MazeEventRows
	DialogRows      = eventzhuge.DialogRows
	NoteRows        = eventzhuge.NoteRows
	NoteMissionRows = eventzhuge.NoteMissionRows
	ShopRows        = eventzhuge.ShopRows
	ShopItemRows    = eventzhuge.ShopItemRows

	BlockCount   = eventzhuge.BlockCount
	DailyFree    = eventzhuge.DailyFree
	DailySweep   = eventzhuge.DailySweep
	MaxEnergy    = eventzhuge.MaxEnergy
	RecoverUnits = eventzhuge.RecoverUnits
	RecoverCost  = eventzhuge.RecoverCost
	RecoverItem  = eventzhuge.RecoverItem
	SkipCrystal  = eventzhuge.SkipCrystal
	SkipEnergy   = eventzhuge.SkipEnergy
	NotebookItem = eventzhuge.NotebookItem
	NotebookNum  = eventzhuge.NotebookNum

	MapRows    = 5
	MapColumns = 4
	PageCells  = MapRows * MapColumns
	ItemLogCap = 20
	PartnerMax = 15
	PetMax     = 3
	ShopBagMax = 10
)

var (
	ErrInvalid     = errors.New("zhuge invalid request")
	ErrRefused     = errors.New("zhuge refused")
	ErrUnavailable = errors.New("zhuge unavailable")
	ErrNoRow       = errors.New("zhuge state row absent")
)

// Catalogue row aliases keep the domain code reading as one catalogue.
type (
	Catalog     = eventzhuge.Catalog
	Partner     = eventzhuge.Partner
	Pet         = eventzhuge.Pet
	Skill       = eventzhuge.Skill
	Block       = eventzhuge.Block
	MazeEvent   = eventzhuge.MazeEvent
	Dialog      = eventzhuge.Dialog
	Note        = eventzhuge.Note
	NoteMission = eventzhuge.NoteMission
	ShopRow     = eventzhuge.ShopRow
	ShopItem    = eventzhuge.ShopItem
	SweepEvent  = eventzhuge.SweepEvent
	SweepCost   = eventzhuge.SweepCost
	Summon      = eventzhuge.Summon
	Gift        = eventzhuge.Gift
	GiftItem    = eventzhuge.GiftItem
	DropboxRow  = eventzhuge.DropboxRow
	BoxOverlay  = eventzhuge.BoxOverlay
)

// BaseInfo is every ZR §1 base_info field (21 in total).
type BaseInfo struct {
	IsPassed         int64   `json:"is_passed"`
	SummonType       int64   `json:"summon_type"`
	Missions         []int64 `json:"missions"`
	IsAwarded        int64   `json:"is_awarded"`
	DayCount         int64   `json:"day_count"`
	ExtraPartnerNum  int64   `json:"extra_partner_num"`
	FightFail        int64   `json:"fight_fail"`
	EventID          int64   `json:"event_id"`
	IsAvoid          int64   `json:"is_avoid"`
	CurPoint         int64   `json:"cur_point"`
	LeastUseCost     int64   `json:"least_use_cost"`
	SkinLeastUseCost int64   `json:"skin_least_use_cost"`
	SweepEnergy      int64   `json:"sweep_energy"`
	CurShopNum       int64   `json:"cur_shop_num"`
	ExtraShopNum     int64   `json:"extra_shop_num"`
	CurEnergy        int64   `json:"cur_energy"`
	PassCount        int64   `json:"pass_count"`
	BlockNum         int64   `json:"block_num"`
	CurCost          int64   `json:"cur_cost"`
	FreeTimes        int64   `json:"free_times"`
	Status           int64   `json:"status"`
}

// MemberInfo is one member_infos row. Health: 0 untouched/alive full, 1
// wounded alive, 2 sacrificed/dead. hp drives the alive check.
type MemberInfo struct {
	TableID     int64 `json:"table_id"`
	InitID      int64 `json:"init_id"`
	HP          int64 `json:"hp"`
	MaxHP       int64 `json:"max_hp"`
	Health      int64 `json:"health"`
	MP          int64 `json:"mp"`
	PartnerType int64 `json:"partner_type"`
}

// MapPoint is one points[index] row.
type MapPoint struct {
	X          int64 `json:"x"`
	Y          int64 `json:"y"`
	Point      int64 `json:"point"`
	EventID    int64 `json:"event_id"`
	DialogID   int64 `json:"dialog_id"`
	IsPassed   int64 `json:"is_passed"`
	IsSearched int64 `json:"is_searched"`
}

// MapInfo is the 5x4 page map (Map[x][y] = point index) plus all 40 points.
type MapInfo struct {
	Map    [][]int64  `json:"map"`
	Points []MapPoint `json:"points"`
}

// BossInfo is the teleport boss display object (L2 settles it).
type BossInfo struct {
	IsPassed  int64 `json:"is_passed"`
	CurDamage int64 `json:"cur_damage"`
	FreeTimes int64 `json:"free_times"`
	TotalHP   int64 `json:"total_hp"`
}

// NoteInfo is the notebook state object.
type NoteInfo struct {
	BlackTask int64 `json:"black_task"`
	WhiteTask int64 `json:"white_task"`
	CurSelect int64 `json:"cur_select"`
}

// LadderRow is one player's least stamina cost in an occurrence.
type LadderRow struct {
	Player identity.PlayerID
	Least  int64
}

// ItemLog is one of the last 20 grants.
type ItemLog struct {
	ItemID  int64 `json:"item_id"`
	ItemNum int64 `json:"item_num"`
	At      int64 `json:"time"`
}

// MemberBuff records an ADD_BUFF target and buff id (magnitude UNKNOWN).
type MemberBuff struct {
	PartnerInitID int64 `json:"partner_init_id"`
	BuffID        int64 `json:"buff_id"`
}

// State is one player's event 1109 progress payload. ResetDay lives beside the
// payload in its own column.
type State struct {
	ResetDay    int64        `json:"-"`
	Base        BaseInfo     `json:"base_info"`
	Members     []MemberInfo `json:"member_infos"`
	Map         MapInfo      `json:"map_info"`
	Boss        BossInfo     `json:"boss_info"`
	Note        NoteInfo     `json:"note_info"`
	SkillEffect int64        `json:"skill_effect"`
	Purchases   []int64      `json:"purchases,omitempty"`
	ItemLog     []ItemLog    `json:"item_logs,omitempty"`
	Buffs       []MemberBuff `json:"buffs,omitempty"`
}

// Initial is the never-played state of one occurrence day (ZR §5 values).
func Initial(catalog Catalog, day int64) (State, error) {
	totalHP, err := catalog.MiscInt("zhuge_teleport_hp")
	if err != nil {
		return State{}, ErrUnavailable
	}
	return State{
		ResetDay: day,
		Base: BaseInfo{
			IsPassed:         0,
			SummonType:       26,
			Missions:         make([]int64, NoteMissionRows),
			IsAwarded:        0,
			DayCount:         1,
			ExtraPartnerNum:  0,
			FightFail:        0,
			EventID:          0,
			IsAvoid:          0,
			CurPoint:         0,
			LeastUseCost:     0,
			SkinLeastUseCost: 0,
			SweepEnergy:      DailySweep,
			CurShopNum:       0,
			ExtraShopNum:     0,
			CurEnergy:        MaxEnergy,
			PassCount:        0,
			BlockNum:         BlockCount,
			CurCost:          0,
			FreeTimes:        DailyFree,
			Status:           0,
		},
		Members: []MemberInfo{},
		Map:     MapInfo{Map: [][]int64{}, Points: []MapPoint{}},
		Boss:    BossInfo{IsPassed: 0, CurDamage: 0, FreeTimes: 1, TotalHP: totalHP},
		Note:    NoteInfo{},
	}, nil
}

// ResetDaily applies the lazy 05:00 reset: a new game day advances day_count
// clamped 1..9 and restores the daily notebook, free entry, sweep and boss
// counters. Run progress persists.
func ResetDaily(state State, day int64) State {
	if state.ResetDay == day {
		return state
	}
	out := Clone(state)
	if day > state.ResetDay {
		elapsed := day - state.ResetDay
		out.Base.DayCount += elapsed
		if out.Base.DayCount > DefaultDays {
			out.Base.DayCount = DefaultDays
		}
	}
	if out.Base.DayCount < 1 {
		out.Base.DayCount = 1
	}
	out.ResetDay = day
	for index := range out.Base.Missions {
		out.Base.Missions[index] = 0
	}
	out.Base.IsAwarded = 0
	out.Base.FreeTimes = DailyFree
	out.Base.SweepEnergy = DailySweep
	out.Boss.FreeTimes = 1
	return out
}

// Clone deep-copies the slices a transition may append to.
func Clone(state State) State {
	out := state
	out.Base.Missions = append([]int64(nil), state.Base.Missions...)
	out.Members = append([]MemberInfo(nil), state.Members...)
	out.Buffs = append([]MemberBuff(nil), state.Buffs...)
	out.ItemLog = append([]ItemLog(nil), state.ItemLog...)
	out.Purchases = append([]int64(nil), state.Purchases...)
	out.Map.Map = make([][]int64, len(state.Map.Map))
	for index, row := range state.Map.Map {
		out.Map.Map[index] = append([]int64(nil), row...)
	}
	out.Map.Points = append([]MapPoint(nil), state.Map.Points...)
	return out
}

// Validate checks every field the payload reader indexes.
func (state State) Validate() error {
	if state.ResetDay < 0 {
		return errors.New("zhuge state reset day")
	}
	base := state.Base
	if len(base.Missions) != NoteMissionRows {
		return errors.New("zhuge state missions length")
	}
	if base.IsPassed < 0 || base.IsPassed > 1 || base.IsAwarded < 0 || base.IsAwarded > 1 || base.Status < 0 || base.Status > 1 {
		return errors.New("zhuge state flags")
	}
	if base.SummonType != 26 && base.SummonType != 27 && base.SummonType != 32 {
		return fmt.Errorf("zhuge state summon type %d", base.SummonType)
	}
	if base.DayCount < 1 || base.DayCount > DefaultDays || base.BlockNum != BlockCount {
		return errors.New("zhuge state day/block")
	}
	if base.CurEnergy < 0 || base.CurEnergy > MaxEnergy || base.PassCount < 0 || base.PassCount > BlockCount || base.CurCost < 0 ||
		base.FreeTimes < 0 || base.SweepEnergy < 0 || base.LeastUseCost < 0 || base.SkinLeastUseCost < 0 ||
		base.ExtraPartnerNum < 0 || base.CurShopNum < 0 || base.ExtraShopNum < 0 {
		return errors.New("zhuge state counter")
	}
	for _, mission := range base.Missions {
		if mission < 0 {
			return errors.New("zhuge state mission counter")
		}
	}
	for _, member := range state.Members {
		if member.TableID <= 0 || member.InitID <= 0 || member.MaxHP <= 0 || member.HP < 0 || member.HP > member.MaxHP ||
			member.Health < 0 || member.Health > 2 || member.MP < 0 || member.MP > 1000 || member.PartnerType < 0 || member.PartnerType > 5 {
			return fmt.Errorf("zhuge state member %d", member.InitID)
		}
	}
	if len(state.Map.Points) != 0 {
		if len(state.Map.Points) != BlockCount+1 {
			return errors.New("zhuge state points length")
		}
		if len(state.Map.Map) != MapRows {
			return errors.New("zhuge state map rows")
		}
		for _, row := range state.Map.Map {
			if len(row) != MapColumns {
				return errors.New("zhuge state map columns")
			}
			for _, index := range row {
				if index <= 0 || index > BlockCount {
					return errors.New("zhuge state map index")
				}
			}
		}
		for index := 1; index <= BlockCount; index++ {
			point := state.Map.Points[index]
			if point.X < 1 || point.X > MapRows || point.Y < 1 || point.Y > MapColumns || point.Point < 0 || point.Point > 7 ||
				point.IsPassed < 0 || point.IsPassed > 1 || point.IsSearched < 0 || point.IsSearched > 1 {
				return fmt.Errorf("zhuge state point %d", index)
			}
		}
	}
	if state.Boss.TotalHP <= 0 || state.Boss.CurDamage < 0 || state.Boss.CurDamage > state.Boss.TotalHP || state.Boss.FreeTimes < 0 || state.Boss.IsPassed < 0 || state.Boss.IsPassed > 1 {
		return errors.New("zhuge state boss")
	}
	if state.Note.BlackTask < 0 || state.Note.WhiteTask < 0 || state.Note.CurSelect < 0 || state.SkillEffect < 0 {
		return errors.New("zhuge state note")
	}
	if len(state.ItemLog) > ItemLogCap {
		return errors.New("zhuge state item log")
	}
	if len(state.Purchases) > ShopItemRows {
		return errors.New("zhuge state purchases")
	}
	for _, purchases := range state.Purchases {
		if purchases < 0 {
			return errors.New("zhuge state purchase counter")
		}
	}
	return nil
}

// ParsePipeIDs reads the client's "id|id|..." request shape; "" is empty.
func ParsePipeIDs(raw string) ([]int64, error) {
	if strings.TrimSpace(raw) == "" {
		return []int64{}, nil
	}
	parts := strings.Split(raw, "|")
	out := make([]int64, 0, len(parts))
	for _, part := range parts {
		value, err := strconv.ParseInt(strings.TrimSpace(part), 10, 64)
		if err != nil || value <= 0 {
			return nil, ErrInvalid
		}
		out = append(out, value)
	}
	return out, nil
}

// FormatPipeIDs writes the client "id|id|..." shape.
func FormatPipeIDs(ids []int64) string {
	parts := make([]string, 0, len(ids))
	for _, id := range ids {
		parts = append(parts, strconv.FormatInt(id, 10))
	}
	return strings.Join(parts, "|")
}

// Details is the full details object every listing and team reply carries.
func Details(state State) map[string]any {
	members := make([]any, 0, len(state.Members))
	for _, member := range state.Members {
		members = append(members, map[string]any{
			"table_id": member.TableID, "init_id": member.InitID, "hp": member.HP, "max_hp": member.MaxHP,
			"health": member.Health, "mp": member.MP, "partner_type": member.PartnerType,
		})
	}
	// The client indexes points[cur_point] and map[x][y] into points[1..40];
	// the internal zero slot is not part of the wire array. Fog is the wire's
	// only job: an area's object stays event_id 0 until the team has searched
	// it or an orthogonally adjacent area (ZhugeNewAdventureWindow.lua:198-300
	// draws an object only for a point==0 cell with event_id>0; :479-489 is the
	// only place the client enables a moved-to area, so the same radius reveals).
	revealed := revealedPoints(state)
	points := make([]any, 0, BlockCount)
	for index := 1; index <= BlockCount && index < len(state.Map.Points); index++ {
		point := state.Map.Points[index]
		eventID, dialogID := point.EventID, point.DialogID
		if !revealed[index] {
			eventID, dialogID = 0, 0
		}
		pointCost := point.Point
		if index == int(state.Base.CurPoint) {
			// ZhugeNewAdventureWindow.lua:64-82 (initData) and :529-575
			// (touchNode) only re-anchor the avatar on a point==0 area, and
			// :307-311 disables the current area then. Projecting the current
			// area at zero cost is what makes the stock window follow a move;
			// the stored cost stays in the state and is charged again on a
			// re-entry (the client's own checkCanTouch does the same).
			pointCost = 0
		}
		points = append(points, map[string]any{
			"x": point.X, "y": point.Y, "point": pointCost, "event_id": eventID, "dialog_id": dialogID,
			"is_passed": point.IsPassed, "is_searched": point.IsSearched,
		})
	}
	gameMap := make([]any, 0, len(state.Map.Map))
	for _, row := range state.Map.Map {
		gameMap = append(gameMap, append([]int64(nil), row...))
	}
	missions := make([]any, 0, len(state.Base.Missions))
	for _, mission := range state.Base.Missions {
		missions = append(missions, mission)
	}
	return map[string]any{
		"base_info": map[string]any{
			"is_passed": state.Base.IsPassed, "summon_type": state.Base.SummonType, "missions": missions,
			"is_awarded": state.Base.IsAwarded, "day_count": state.Base.DayCount, "extra_partner_num": state.Base.ExtraPartnerNum,
			"fight_fail": state.Base.FightFail, "event_id": state.Base.EventID, "is_avoid": state.Base.IsAvoid,
			"cur_point": state.Base.CurPoint, "least_use_cost": state.Base.LeastUseCost, "skin_least_use_cost": state.Base.SkinLeastUseCost,
			"sweep_energy": state.Base.SweepEnergy, "cur_shop_num": state.Base.CurShopNum, "extra_shop_num": state.Base.ExtraShopNum,
			"cur_energy": state.Base.CurEnergy, "pass_count": state.Base.PassCount, "block_num": state.Base.BlockNum,
			"cur_cost": state.Base.CurCost, "free_times": state.Base.FreeTimes, "status": state.Base.Status,
		},
		"member_infos": members,
		"map_info":     map[string]any{"map": gameMap, "points": points},
		"boss_info":    map[string]any{"is_passed": state.Boss.IsPassed, "cur_damage": state.Boss.CurDamage, "free_times": state.Boss.FreeTimes, "total_hp": state.Boss.TotalHP},
		"note_info":    NoteObject(state.Note),
		"skill_effect": state.SkillEffect,
		"awards":       []any{},
	}
}

// revealedPoints is the wire fog-of-war over the current page: an area is
// known once the team has searched it or an orthogonally adjacent area. It is
// re-derived from is_searched every projection, so no visibility column joins
// the payload, and a page's explored coordinates never reveal the next page's
// same (x,y) cell.
func revealedPoints(state State) [BlockCount + 1]bool {
	var revealed [BlockCount + 1]bool
	sources := make([]int, 0, BlockCount+1)
	for index := 1; index <= BlockCount && index < len(state.Map.Points); index++ {
		if state.Map.Points[index].IsSearched != 0 {
			sources = append(sources, index)
		}
	}
	if state.Base.CurPoint > 0 && int(state.Base.CurPoint) < len(state.Map.Points) {
		sources = append(sources, int(state.Base.CurPoint))
	}
	for _, source := range sources {
		origin := state.Map.Points[source]
		for index := 1; index <= BlockCount && index < len(state.Map.Points); index++ {
			if (index-1)/PageCells != (source-1)/PageCells {
				continue
			}
			if index == source || orthogonallyAdjacent(origin, state.Map.Points[index]) {
				revealed[index] = true
			}
		}
	}
	return revealed
}

func orthogonallyAdjacent(a, b MapPoint) bool {
	dx := a.X - b.X
	if dx < 0 {
		dx = -dx
	}
	dy := a.Y - b.Y
	if dy < 0 {
		dy = -dy
	}
	return dx+dy == 1
}

// NoteObject is the bare note_info reply root of 2183/2184/2185.
func NoteObject(note NoteInfo) map[string]any {
	return map[string]any{"black_task": note.BlackTask, "white_task": note.WhiteTask, "cur_select": note.CurSelect}
}

// BaseObject is the bare base_info reply root of 2179/2195/2202.
func BaseObject(state State) map[string]any {
	return Details(state)["base_info"].(map[string]any)
}

// BossObject is the bare boss_info reply root of 2194.
func BossObject(state State) map[string]any {
	return map[string]any{"is_passed": state.Boss.IsPassed, "cur_damage": state.Boss.CurDamage, "free_times": state.Boss.FreeTimes, "total_hp": state.Boss.TotalHP}
}
