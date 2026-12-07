package wavee14b

import (
	"errors"
	"fmt"
)

var (
	// ErrInvalid is a malformed request or table row.
	ErrInvalid = errors.New("wave e14b: invalid request")
	// ErrRefused is one permanent rule refusal.
	ErrRefused = errors.New("wave e14b: refused")
)

// State is the mutable per-(occurrence, player) Snow Brawl state stored in one
// claim row (period state, tier 1).
type State struct {
	Coin         int64   `json:"coin"`
	GachaCount   int64   `json:"gacha_count"`
	Point        int64   `json:"point"`
	Rank         int64   `json:"rank"`
	EffectID     int64   `json:"effect_id"`
	Defense      []int64 `json:"defense"`
	EnemyID      int64   `json:"enemy_id"`
	Enemies      []int64 `json:"enemies"`
	Exp          int64   `json:"exp"`
	Level        int64   `json:"level"`
	Color        int64   `json:"color"`
	PromoteAttrs []int64 `json:"promote_attrs"`
}

// NewState is an untouched activity state.
func NewState() State {
	return State{Point: DefaultPoint, Level: 1, Color: 1, PromoteAttrs: make([]int64, AttrSlots)}
}

// Normalize repairs a stored state and recomputes the derived level and color.
func (s State) Normalize() State {
	next := s
	if next.Coin < 0 {
		next.Coin = 0
	}
	if next.GachaCount < 0 {
		next.GachaCount = 0
	}
	if next.Point <= 0 {
		next.Point = DefaultPoint
	}
	if next.Rank < 0 {
		next.Rank = 0
	}
	if next.Exp < 0 {
		next.Exp = 0
	}
	if next.Exp > MaxExp {
		next.Exp = MaxExp
	}
	next.Level = LevelForExp(next.Exp)
	next.Color = ColorForLevel(next.Level)
	next.PromoteAttrs = fitAttrs(next.PromoteAttrs)
	if _, found := EffectFor(next.EffectID); !found || !EffectAllowed(next.Level, next.EffectID) {
		next.EffectID = 0
	}
	next.Defense = fitFormation(next.Defense)
	next.Enemies = fitEnemies(next.Enemies)
	return next
}

// Reward is one granted item line.
type Reward struct {
	ItemID int64
	Amount int64
}

// AddExp spends itemNum level items. The returned state carries the clamped exp
// and the level and color the client reads back.
func AddExp(s State, itemNum int64) (State, error) {
	next := s.Normalize()
	if itemNum <= 0 {
		return next, fmt.Errorf("%w: item_num %d", ErrInvalid, itemNum)
	}
	if next.Exp >= MaxExp {
		return next, fmt.Errorf("%w: the partner is at the level cap", ErrRefused)
	}
	if itemNum > (MaxExp-next.Exp)/LevelItemExp+1 {
		return next, fmt.Errorf("%w: item_num %d exceeds the cap", ErrInvalid, itemNum)
	}
	next.Exp = min(next.Exp+itemNum*LevelItemExp, MaxExp)
	next.Level = LevelForExp(next.Exp)
	next.Color = ColorForLevel(next.Level)
	if !EffectAllowed(next.Level, next.EffectID) {
		next.EffectID = 0
	}
	return next, nil
}

// AddAttr spends one attr item per point. indexes are 1-based slots and nums the
// points added to each; the whole seven-slot array is returned.
func AddAttr(s State, indexes, nums []int64) (State, error) {
	next := s.Normalize()
	if len(indexes) != len(nums) || len(indexes) == 0 {
		return next, fmt.Errorf("%w: attr pairs", ErrInvalid)
	}
	points := int64(0)
	for index := range indexes {
		slot := indexes[index]
		num := nums[index]
		if slot < 1 || slot > AttrSlots || num <= 0 {
			return next, fmt.Errorf("%w: attr slot %d num %d", ErrInvalid, slot, num)
		}
		if next.PromoteAttrs[slot-1]+num > MaxAttrPoint {
			return next, fmt.Errorf("%w: attr slot %d is capped", ErrRefused, slot)
		}
		points += num
	}
	for index := range indexes {
		next.PromoteAttrs[indexes[index]-1] += nums[index]
	}
	if points <= 0 {
		return next, fmt.Errorf("%w: no attr points", ErrInvalid)
	}
	return next, nil
}

// DrawGacha spends one token, advances the recycle counter and returns the row.
func DrawGacha(s State, value uint64) (State, GachaRow, error) {
	next := s.Normalize()
	if next.Coin < 1 {
		return next, GachaRow{}, fmt.Errorf("%w: no gacha token", ErrRefused)
	}
	index, err := GachaIndex(value)
	if err != nil {
		return next, GachaRow{}, err
	}
	row := GachaRows[index]
	next.Coin--
	next.GachaCount++
	return next, row, nil
}

// Recycle spends RecycleThreshold pulls for the recycle gift.
func Recycle(s State) (State, Reward, error) {
	next := s.Normalize()
	if next.GachaCount < RecycleThreshold {
		return next, Reward{}, fmt.Errorf("%w: only %d pulls", ErrRefused, next.GachaCount)
	}
	next.GachaCount -= RecycleThreshold
	return next, Reward{ItemID: RecycleGiftItemID, Amount: RecycleGiftNum}, nil
}

// BuyTokens spends diamonds for a token pack.
func BuyTokens(s State, row ShopRow) (State, error) {
	if row.GearID <= 0 || row.CoinNum <= 0 || row.Diamond < 0 {
		return s.Normalize(), fmt.Errorf("%w: shop row %+v", ErrInvalid, row)
	}
	next := s.Normalize()
	next.Coin += row.CoinNum
	return next, nil
}

// SetDefense replaces the defense formation.
func SetDefense(s State, formation []int64) (State, error) {
	if err := ValidateFormation(formation); err != nil {
		return s.Normalize(), err
	}
	next := s.Normalize()
	next.Defense = append([]int64(nil), formation...)
	return next, nil
}

// SetEnemies records the opponents MID 2534 offered, so 2535/2536 can verify the
// enemy id came from this player's own match list.
func SetEnemies(s State, enemies []int64) State {
	next := s.Normalize()
	next.Enemies = append([]int64(nil), enemies...)
	return next
}

// EnemyAllowed reports whether enemyID is one of the recorded match candidates.
func (s State) EnemyAllowed(enemyID int64) bool {
	for _, id := range s.Enemies {
		if id == enemyID {
			return true
		}
	}
	return false
}

// EquipEffect selects an unlocked effect.
func EquipEffect(s State, effectID int64) (State, error) {
	effect, found := EffectFor(effectID)
	if !found {
		return s.Normalize(), fmt.Errorf("%w: effect %d", ErrInvalid, effectID)
	}
	next := s.Normalize()
	if !EffectAllowed(next.Level, effect.ID) {
		return next, fmt.Errorf("%w: effect %d is locked", ErrRefused, effect.ID)
	}
	next.EffectID = effect.ID
	return next, nil
}

// ApplyFight records one fight's win or loss. The exact activity Elo formula is
// UNKNOWN; the owner chose a fixed 20-point swing, floored at DefaultPoint.
func ApplyFight(s State, win bool) State {
	next := s.Normalize()
	if win {
		next.Point += WinPoint
		return next
	}
	next.Point = max(next.Point-LosePoint, DefaultPoint)
	return next
}

// Record is the stored arena battle record.
type Record struct {
	AttackPlayerID  int64  `json:"attack_player_id"`
	AttackName      string `json:"attack_name"`
	DefensePlayerID int64  `json:"defense_player_id"`
	DefenseName     string `json:"defense_name"`
	AttackEffectID  int64  `json:"attack_effect_id"`
	DefenseEffectID int64  `json:"defense_effect_id"`
	AttackLevel     int64  `json:"attack_level"`
	DefenseLevel    int64  `json:"defense_level"`
	AttackRegion    int64  `json:"attack_region"`
	DefenseRegion   int64  `json:"defense_region"`
	IsWin           int64  `json:"is_win"`
	Time            int64  `json:"time"`
	ReportKey       int64  `json:"report_key"`
}

// ValidateFormation checks a stock battle formation: one to five distinct
// positive hero ids.
func ValidateFormation(formation []int64) error {
	if len(formation) < 1 || len(formation) > 5 {
		return fmt.Errorf("%w: formation length %d", ErrInvalid, len(formation))
	}
	seen := make(map[int64]struct{}, len(formation))
	for _, id := range formation {
		if id <= 0 {
			return fmt.Errorf("%w: hero %d", ErrInvalid, id)
		}
		if _, repeated := seen[id]; repeated {
			return fmt.Errorf("%w: hero %d repeated", ErrInvalid, id)
		}
		seen[id] = struct{}{}
	}
	return nil
}

// HeroTemplate builds a TEMPLATE combat participant parameter object for a
// regular hero, equalized to the snowman's level and color exactly as the
// client's formatNewHeros does.
func HeroTemplate(tableID, level, color int64) map[string]any {
	return map[string]any{
		"player_id": int64(0), "partner_id": tableID, "table_id": tableID,
		"star": int64(5), "lev": level, "color": color,
		"skills":        []any{level, level, level, level, int64(0), int64(0)},
		"equips":        []any{int64(0), int64(0), int64(0), int64(0), int64(0), int64(0)},
		"fumos":         []any{int64(0), int64(0), int64(0), int64(0), int64(0), int64(0)},
		"practice_attr": []any{int64(0), int64(0), int64(0)},
		"skin_ids":      map[string]any{}, "current_skin_id": int64(0), "illusion_skin_id": int64(-1),
		"spirit_equip": []any{}, "spirit_item": []any{},
	}
}

// PartnerTemplate builds the snowman main-role TEMPLATE participant from its
// state.
func PartnerTemplate(s State) map[string]any {
	attrs := make([]any, 0, AttrSlots)
	for _, value := range s.PromoteAttrs {
		attrs = append(attrs, value)
	}
	return map[string]any{
		"player_id": int64(0), "partner_id": PartnerID, "table_id": PartnerID,
		"star": int64(5), "lev": s.Level, "exp": s.Exp, "color": int64(1),
		"skills":        []any{s.Level, s.Level, s.Level, s.Level, int64(0), int64(0)},
		"equips":        []any{int64(0), int64(0), int64(0), int64(0), int64(0), int64(0)},
		"fumos":         []any{int64(0), int64(0), int64(0), int64(0), int64(0), int64(0)},
		"practice_attr": []any{int64(0), int64(0), int64(0)},
		"promote_attrs": attrs,
		"skin_ids":      map[string]any{}, "current_skin_id": int64(0), "illusion_skin_id": int64(-1),
		"spirit_equip": []any{}, "spirit_item": []any{},
	}
}

func fitAttrs(values []int64) []int64 {
	out := make([]int64, AttrSlots)
	for index := 0; index < AttrSlots && index < len(values); index++ {
		out[index] = min(max(values[index], 0), MaxAttrPoint)
	}
	return out
}

func fitFormation(values []int64) []int64 {
	out := make([]int64, 0, len(values))
	for _, value := range values {
		if value > 0 {
			out = append(out, value)
		}
	}
	return out
}

func fitEnemies(values []int64) []int64 {
	out := make([]int64, 0, len(values))
	for _, value := range values {
		if value != 0 {
			out = append(out, value)
		}
	}
	return out
}
