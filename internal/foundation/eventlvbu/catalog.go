// Package eventlvbu holds the generated event 1083 catalogue shape shared by
// the content compiler and the events domain (I11A_EVENT_LVBU_V1 §1). It depends
// on the standard library only, so the content layer and the domain layer can
// both read the same typed rows.
package eventlvbu

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

const (
	ContractID    = "I11A_EVENT_LVBU_V1"
	PolicyID      = "I11A_EVENT_LVBU_POLICY_V1"
	PolicyVersion = 2

	ActivityID  = 1083
	DefaultDays = 14

	CampaignNodes  = 55
	ShopItemRows   = 23
	ExchangeRows   = 14
	MilestoneRows  = 5
	RankAwardRows  = 16
	TeamGroups     = 5
	TeamGroupSize  = 3
	RandomTeamSize = TeamGroups * TeamGroupSize
	TeamSize       = 5
	AwardSlots     = 5
)

// Daily counters the lazy 05:00 reset restores; Validate pins them to misc.lua.
const (
	DailyWalk        = 10
	DailyFreeChanges = 1
	DailyFreeSummons = 1
)

// CampaignNode is one activity_lvbu_campaign row: the linear 0..54 story path.
type CampaignNode struct {
	ID      int64 `json:"id"`
	Type    int64 `json:"type"`
	EventID int64 `json:"event_id"`
	X       int64 `json:"x"`
	Y       int64 `json:"y"`
	NextID  int64 `json:"next_id"`
}

// EventRow is one activity_lvbu_event row. A node event id 10001 rolls one of
// the ten rows by Rate; every other event id has exactly one row.
type EventRow struct {
	ID      int64 `json:"id"`
	EventID int64 `json:"event_id"`
	Rate    int64 `json:"rate"`
	Story   int64 `json:"story"`
	Dollars int64 `json:"dollars"`
	Walk    int64 `json:"walk"`
}

// ShopItem is one activity_lvbu_shop_item row (owned table rows stay in the
// catalogue; L2 consumes them).
type ShopItem struct {
	ID        int64  `json:"id"`
	GiftID    int64  `json:"gift_id"`
	SellPrice int64  `json:"sell_price"`
	ShowItem  int64  `json:"show_item"`
	Special   bool   `json:"special"`
	Unlock    string `json:"unlock"`
}

// Stage is one activity_lvbu_shop_fengxian or activity_lvbu_shop_lvbusp row.
type Stage struct {
	ID          int64 `json:"id"`
	BuyLimit    int64 `json:"buy_limit"`
	Star        int64 `json:"star"`
	AwakenTimes int64 `json:"awaken_times"`
	Price       int64 `json:"price"`
}

// ExchangeRow is one activity_lvbu_exchange lucky-star shop row.
type ExchangeRow struct {
	ID     int64 `json:"id"`
	GiftID int64 `json:"gift_id"`
	Num    int64 `json:"num"`
	VIP    int64 `json:"vip"`
	Cost   int64 `json:"cost"`
	Limit  int64 `json:"limit"`
}

// Milestone is one activity_lvbu_raffle_gift claim threshold.
type Milestone struct {
	ID          int64 `json:"id"`
	RaffleTimes int64 `json:"raffle_times"`
	ItemID      int64 `json:"item_id"`
	GiftID      int64 `json:"gift_id"`
	ItemNum     int64 `json:"item_num"`
}

// MatchRow is one activity_lvbu_match reward row by win count.
type MatchRow struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Dollars int64  `json:"dollars"`
	Point   int64  `json:"point"`
}

// RankAward is one activity_lvbu_award range row.
type RankAward struct {
	ID      int64      `json:"id"`
	Range   [2]int64   `json:"range"`
	Diamond int64      `json:"diamond"`
	Items   []GiftItem `json:"items"`
}

// SummonRow is one summon.lua 21/22 row with the parsed cost and draw ladder.
type SummonRow struct {
	Type           int64   `json:"type"`
	Name           string  `json:"name"`
	CostType       int64   `json:"cost_type"`
	Crystal        []int64 `json:"crystal"`
	Draws          []int64 `json:"draws"`
	Dropbox        int64   `json:"dropbox"`
	SuperDropbox   int64   `json:"super_dropbox"`
	SpecialDropbox int64   `json:"special_dropbox"`
	RateBottom     int64   `json:"rate_bottom"`
	RateStep       string  `json:"rate_step"`
	SummonSpecial  int64   `json:"summon_special"`
}

// TeamPool is one activity_lvbu_team_select pool row.
type TeamPool struct {
	ID     int64 `json:"id"`
	DropID int64 `json:"drop_id"`
	Weight int64 `json:"weight"`
}

// TeamHero is one activity_lvbu_team_hero pool member.
type TeamHero struct {
	ID     int64 `json:"id"`
	DropID int64 `json:"drop_id"`
	HeroID int64 `json:"hero_id"`
	Weight int64 `json:"weight"`
}

// GiftItem is one item line inside a gift row.
type GiftItem struct {
	ItemID  int64 `json:"item_id"`
	ItemNum int64 `json:"item_num"`
}

// Gift is one referenced gift.lua row, normalized for the event children.
type Gift struct {
	ID           int64      `json:"id"`
	Items        []GiftItem `json:"items,omitempty"`
	Drops        int64      `json:"drops,omitempty"`
	Crystal      int64      `json:"crystal,omitempty"`
	Mana         int64      `json:"mana,omitempty"`
	Energy       int64      `json:"energy,omitempty"`
	LuckyCoin    int64      `json:"lucky_coin,omitempty"`
	ArenaCoin    int64      `json:"arena_coin,omitempty"`
	MarchCoin    int64      `json:"march_coin,omitempty"`
	Friendship   int64      `json:"friendship_coin,omitempty"`
	SkinFragment int64      `json:"skin_fragment,omitempty"`
	SummonID     int64      `json:"summon_id,omitempty"`
	Equip        string     `json:"equip,omitempty"`
	Exp          int64      `json:"exp,omitempty"`
	Badge        int64      `json:"badge,omitempty"`
	Soul         int64      `json:"soul,omitempty"`
	VIP          int64      `json:"vip,omitempty"`
	ExBadge      int64      `json:"ex_badge,omitempty"`
	TutorCoin    int64      `json:"tutor_coin,omitempty"`
	SkinCoin     int64      `json:"skin_coin,omitempty"`
	SpiritEnergy int64      `json:"spirit_energy,omitempty"`
}

// DropboxRow is one dropbox.lua roll line.
type DropboxRow struct {
	ID      int64 `json:"id"`
	ItemID  int64 `json:"item_id"`
	ItemNum int64 `json:"item_num"`
	Rate    int64 `json:"rate"`
}

// Catalog is the immutable generated event 1083 content revision artefact.
type Catalog struct {
	Schema        int64                   `json:"schema_version"`
	Contract      string                  `json:"contract_id"`
	PolicyID      string                  `json:"policy_id"`
	PolicyVersion int64                   `json:"policy_version"`
	ActivityID    int64                   `json:"activity_id"`
	DefaultDays   int64                   `json:"default_days"`
	Campaign      []CampaignNode          `json:"campaign"`
	Events        []EventRow              `json:"events"`
	ShopItems     []ShopItem              `json:"shop_items"`
	Fengxian      []Stage                 `json:"fengxian"`
	LvbuSP        []Stage                 `json:"lvbusp"`
	Exchange      []ExchangeRow           `json:"exchange"`
	Milestones    []Milestone             `json:"milestones"`
	Match         []MatchRow              `json:"match"`
	RankAwards    []RankAward             `json:"rank_awards"`
	Summon        []SummonRow             `json:"summon"`
	Misc          map[string]string       `json:"misc"`
	TeamSelect    []TeamPool              `json:"team_select"`
	TeamHero      []TeamHero              `json:"team_hero"`
	Gifts         []Gift                  `json:"gifts"`
	Dropboxes     map[string][]DropboxRow `json:"dropboxes"`
}

// requiredMiscKeys are the client misc.lua keys the events owner reads.
var requiredMiscKeys = []string{
	"lvbu_repair_dollar", "lvbu_walk_total", "lvbu_walk_once", "lvbu_hero_numb",
	"lvbu_hero_time", "lvbu_win_most", "lvbu_false_numb", "lvbu_cost_once",
	"lvbu_cost_five", "lvbu_luck_once", "lvbu_luck_max", "lvbu_walk_buy",
	"lvbu_team_free", "lvbu_team_change", "lvbu_match_charge", "lvbu_broken_card",
	"lvbu_match_ticket", "lvbu_partner_id", "lvlingqi_partner_id", "lvbu_vip_limit",
	"lvbu_card_campaign", "lvbu_start_team", "activity_lvbu_shop_fengxian_item_id",
	"activity_lvbu_fengxian_add_rate", "activity_lvbu_up_add_rate", "lvbu_up_table_id",
	"activity_lvbu_shop_lvbusp_item_id", "lvbu_announce_id", "lvbu_rank_frame",
	"lvbu_top_frame", "lvbu_reward_rank", "lvbu_exchange_item",
}

// Validate checks the fixed catalogue shape the contract pins.
func (c Catalog) Validate() error {
	if c.Schema != 1 || c.Contract != ContractID || c.PolicyID != PolicyID || c.PolicyVersion != PolicyVersion || c.ActivityID != ActivityID || c.DefaultDays != DefaultDays {
		return errors.New("lvbu catalog envelope")
	}
	if err := c.validateCampaign(); err != nil {
		return err
	}
	if err := c.validateEvents(); err != nil {
		return err
	}
	if err := c.validateRows(); err != nil {
		return err
	}
	if err := c.validateGifts(); err != nil {
		return err
	}
	for _, key := range requiredMiscKeys {
		if _, present := c.Misc[key]; !present {
			return fmt.Errorf("lvbu catalog misc key %q", key)
		}
	}
	if walkTotal, err := c.MiscInt("lvbu_walk_total"); err != nil || walkTotal != DailyWalk {
		return errors.New("lvbu catalog walk total")
	}
	if teamFree, err := c.MiscInt("lvbu_team_free"); err != nil || teamFree != DailyFreeChanges {
		return errors.New("lvbu catalog free team changes")
	}
	if len(c.TeamSelect) == 0 || len(c.TeamHero) == 0 {
		return errors.New("lvbu catalog team pool")
	}
	heroes := make(map[int64]struct{}, len(c.TeamHero))
	for _, hero := range c.TeamHero {
		if hero.DropID <= 0 || hero.HeroID <= 0 || hero.Weight <= 0 {
			return errors.New("lvbu catalog team hero")
		}
		heroes[hero.DropID] = struct{}{}
	}
	for _, pool := range c.TeamSelect {
		if pool.DropID <= 0 || pool.Weight <= 0 {
			return errors.New("lvbu catalog team select")
		}
		if _, found := heroes[pool.DropID]; !found {
			return fmt.Errorf("lvbu catalog team pool %d has no hero", pool.DropID)
		}
	}
	return nil
}

func (c Catalog) validateCampaign() error {
	if len(c.Campaign) != CampaignNodes {
		return fmt.Errorf("lvbu catalog campaign rows %d", len(c.Campaign))
	}
	for index, node := range c.Campaign {
		if node.ID != int64(index) || node.Type < 0 || node.Type > 3 || node.EventID < 0 {
			return fmt.Errorf("lvbu catalog campaign node %d", index)
		}
		wantNext := int64(index + 1)
		if index == len(c.Campaign)-1 {
			wantNext = -1
		}
		if node.NextID != wantNext {
			return fmt.Errorf("lvbu catalog campaign node %d next", index)
		}
	}
	return nil
}

func (c Catalog) validateEvents() error {
	seen := make(map[int64]struct{}, len(c.Events))
	byEvent := make(map[int64]int, len(c.Events))
	for _, row := range c.Events {
		if row.ID <= 0 || row.EventID <= 0 || row.Rate <= 0 || row.Story < 0 || row.Walk < -1 || row.Walk > 1 {
			return fmt.Errorf("lvbu catalog event %d", row.ID)
		}
		if _, duplicate := seen[row.ID]; duplicate {
			return fmt.Errorf("lvbu catalog event duplicate %d", row.ID)
		}
		seen[row.ID] = struct{}{}
		byEvent[row.EventID]++
	}
	for _, node := range c.Campaign {
		if node.EventID == 0 {
			continue
		}
		if byEvent[node.EventID] == 0 {
			return fmt.Errorf("lvbu catalog campaign node %d event %d has no row", node.ID, node.EventID)
		}
	}
	return nil
}

func (c Catalog) validateRows() error {
	if len(c.ShopItems) != ShopItemRows {
		return fmt.Errorf("lvbu catalog shop rows %d", len(c.ShopItems))
	}
	for index, row := range c.ShopItems {
		if row.ID != int64(index+1) || row.GiftID <= 0 || row.SellPrice <= 0 {
			return fmt.Errorf("lvbu catalog shop row %d", index)
		}
	}
	if len(c.Fengxian) != 4 {
		return errors.New("lvbu catalog fengxian rows")
	}
	for index, row := range c.Fengxian {
		if row.ID != int64(index+1) || row.BuyLimit == 0 || row.Price <= 0 || row.Star <= 0 {
			return fmt.Errorf("lvbu catalog fengxian row %d", index)
		}
	}
	if len(c.LvbuSP) != 2 {
		return errors.New("lvbu catalog lvbusp rows")
	}
	for index, row := range c.LvbuSP {
		if row.ID != int64(index+1) || row.BuyLimit == 0 || row.Price <= 0 {
			return fmt.Errorf("lvbu catalog lvbusp row %d", index)
		}
	}
	if len(c.Exchange) != ExchangeRows {
		return fmt.Errorf("lvbu catalog exchange rows %d", len(c.Exchange))
	}
	for index, row := range c.Exchange {
		if row.ID != int64(index+1) || row.GiftID <= 0 || row.Cost <= 0 || row.Num <= 0 || (row.Limit != -1 && row.Limit <= 0) {
			return fmt.Errorf("lvbu catalog exchange row %d", index)
		}
	}
	if len(c.Milestones) != MilestoneRows {
		return fmt.Errorf("lvbu catalog milestone rows %d", len(c.Milestones))
	}
	for index, row := range c.Milestones {
		if row.ID != int64(index+1) || row.RaffleTimes <= 0 || row.GiftID <= 0 || row.ItemID <= 0 || row.ItemNum <= 0 {
			return fmt.Errorf("lvbu catalog milestone row %d", index)
		}
	}
	if len(c.Match) != 9 {
		return fmt.Errorf("lvbu catalog match rows %d", len(c.Match))
	}
	for index, row := range c.Match {
		if row.ID != int64(index) || row.Dollars < 0 || row.Point < 0 {
			return fmt.Errorf("lvbu catalog match row %d", index)
		}
	}
	if len(c.RankAwards) != RankAwardRows {
		return fmt.Errorf("lvbu catalog rank award rows %d", len(c.RankAwards))
	}
	for index, row := range c.RankAwards {
		if row.ID != int64(index+1) || row.Range[0] <= 0 || row.Range[1] < row.Range[0] || row.Diamond < 0 {
			return fmt.Errorf("lvbu catalog rank award row %d", index)
		}
	}
	if err := c.validateSummon(); err != nil {
		return err
	}
	return nil
}

func (c Catalog) validateSummon() error {
	seen := make(map[int64]bool, len(c.Summon))
	for _, row := range c.Summon {
		if row.Type <= 0 || len(row.Crystal) == 0 || len(row.Crystal) != len(row.Draws) || row.Dropbox <= 0 || row.SuperDropbox <= 0 || row.SpecialDropbox <= 0 || row.RateStep == "" {
			return fmt.Errorf("lvbu catalog summon row %d", row.Type)
		}
		for _, cost := range row.Crystal {
			if cost < 0 {
				return fmt.Errorf("lvbu catalog summon cost %d", row.Type)
			}
		}
		for _, draws := range row.Draws {
			if draws <= 0 {
				return fmt.Errorf("lvbu catalog summon draws %d", row.Type)
			}
		}
		seen[row.Type] = true
	}
	if !seen[21] || !seen[22] {
		return errors.New("lvbu catalog summon types 21/22")
	}
	return nil
}

func (c Catalog) validateGifts() error {
	gifts := make(map[int64]Gift, len(c.Gifts))
	for _, gift := range c.Gifts {
		if gift.ID <= 0 {
			return errors.New("lvbu catalog gift id")
		}
		if _, duplicate := gifts[gift.ID]; duplicate {
			return fmt.Errorf("lvbu catalog gift duplicate %d", gift.ID)
		}
		gifts[gift.ID] = gift
		for _, item := range gift.Items {
			if item.ItemID <= 0 || item.ItemNum <= 0 {
				return fmt.Errorf("lvbu catalog gift %d item", gift.ID)
			}
		}
		if gift.Drops != 0 {
			if _, present := c.Dropboxes[strconv.FormatInt(gift.Drops, 10)]; !present {
				return fmt.Errorf("lvbu catalog gift %d dropbox %d", gift.ID, gift.Drops)
			}
		}
	}
	need := func(giftID int64) error {
		if _, present := gifts[giftID]; !present {
			return fmt.Errorf("lvbu catalog gift %d missing", giftID)
		}
		return nil
	}
	for _, row := range c.ShopItems {
		if err := need(row.GiftID); err != nil {
			return err
		}
	}
	for _, row := range c.Exchange {
		if err := need(row.GiftID); err != nil {
			return err
		}
	}
	for _, row := range c.Milestones {
		if err := need(row.GiftID); err != nil {
			return err
		}
	}
	for _, row := range c.Summon {
		for _, dropbox := range []int64{row.Dropbox, row.SuperDropbox, row.SpecialDropbox} {
			rows, present := c.Dropboxes[strconv.FormatInt(dropbox, 10)]
			if !present || len(rows) == 0 {
				return fmt.Errorf("lvbu catalog summon dropbox %d", dropbox)
			}
		}
	}
	return nil
}

// MiscInt reads one integer misc.lua value.
func (c Catalog) MiscInt(key string) (int64, error) {
	raw, present := c.Misc[key]
	if !present {
		return 0, fmt.Errorf("lvbu catalog misc key %q", key)
	}
	value, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil {
		return 0, fmt.Errorf("lvbu catalog misc %q: %w", key, err)
	}
	return value, nil
}

// StartTeam reads the initial five-hero team pipe string.
func (c Catalog) StartTeam() ([]int64, error) {
	raw, present := c.Misc["lvbu_start_team"]
	if !present {
		return nil, errors.New("lvbu catalog start team")
	}
	return ParsePipeIDs(raw)
}

// ParsePipeIDs reads a client "id|id|..." string.
func ParsePipeIDs(raw string) ([]int64, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	parts := strings.Split(raw, "|")
	out := make([]int64, 0, len(parts))
	for _, part := range parts {
		value, err := strconv.ParseInt(strings.TrimSpace(part), 10, 64)
		if err != nil || value <= 0 {
			return nil, fmt.Errorf("invalid pipe id %q", part)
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
