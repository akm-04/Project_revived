// Package eventzhuge holds the generated event 1109 catalogue shape shared by
// the content compiler and the events domain (I11A_EVENT_ZHUGE_V1 §1). It
// depends on the standard library only.
package eventzhuge

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

const (
	ContractID    = "I11A_EVENT_ZHUGE_V1"
	PolicyID      = "I11A_EVENT_ZHUGE_POLICY_V1"
	PolicyVersion = 1

	ActivityID       = 1109
	DefaultDays      = 9
	LevelRequirement = 10

	PartnerRows     = 216
	PetRows         = 16
	SkillRows       = 14
	MazeEventRows   = 36
	DialogRows      = 115
	NoteRows        = 96
	NoteMissionRows = 10
	ShopRows        = 6
	ShopItemRows    = 30
	SweepEventRows  = 14
	SweepCostRows   = 7

	BlockCount   = 40
	DailyFree    = 1
	DailySweep   = 30
	MaxEnergy    = 30
	RecoverUnits = 20
	RecoverCost  = 300
	RecoverItem  = 50001444
	SkipCrystal  = 1500
	SkipEnergy   = 150
	NotebookItem = 50001445
	NotebookNum  = 10
)

// Partner is one zhuge_partner row plus the hero table's is_sx flag.
type Partner struct {
	ID       int64 `json:"id"`
	AwakenID int64 `json:"awaken_id"`
	SkillID  int64 `json:"skill_id"`
	SX       bool  `json:"sx"`
}

// Pet is one zhuge_pet row.
type Pet struct {
	ID       int64 `json:"id"`
	AwakenID int64 `json:"awaken_id"`
}

// Skill is one zhuge_skill row (type 1..7, num is a percentage or count).
type Skill struct {
	ID   int64 `json:"id"`
	Type int64 `json:"type"`
	Num  int64 `json:"num"`
}

// Block is the single zhuge_block_point row: 40 blocks, cost weights 1..7.
type Block struct {
	Range  int64   `json:"range"`
	Points []int64 `json:"points"`
	Rates  []int64 `json:"rates"`
}

// MazeEvent is one zhuge_maze_event row and its two dialog choices.
type MazeEvent struct {
	ID      int64   `json:"id"`
	Rate    int64   `json:"rate"`
	Dialogs []int64 `json:"dialogs"`
}

// Dialog is one zhuge_event_dialog row. A branch row has result_type 0 and a
// weighted Next list; coin_rates is the branch weight vector.
type Dialog struct {
	ID         int64   `json:"id"`
	Next       []int64 `json:"next"`
	CoinRates  []int64 `json:"coin_rates"`
	ResultType int64   `json:"result_type"`
	ResultNum  int64   `json:"result_num"`
	SkillType  int64   `json:"skill_type"`
}

// Note is one zhuge_note row.
type Note struct {
	ID      int64   `json:"id"`
	Type    int64   `json:"type"`
	Rate    int64   `json:"rate"`
	GiftIDs []int64 `json:"gift_ids"`
}

// NoteMission is one zhuge_note_mission row; Req has one column per game day.
type NoteMission struct {
	ID      int64   `json:"id"`
	Req     []int64 `json:"req"`
	IsAddUp bool    `json:"is_add_up"`
}

// ShopRow is one zhuge_shop row (forest item shop, L2).
type ShopRow struct {
	ID     int64    `json:"id"`
	Cost   int64    `json:"cost"`
	Types  []int64  `json:"types"`
	Values []string `json:"values"`
}

// ShopItem is one zhuge_shop_item row (azure shard exchange, L2).
type ShopItem struct {
	ID        int64 `json:"id"`
	GiftID    int64 `json:"gift_id"`
	Price     int64 `json:"price"`
	BuyLimit  int64 `json:"buy_limit"`
	Type      int64 `json:"type"`
	Condition int64 `json:"condition"`
}

// ShopItemOverlay is the §7 named policy row added to the client exchange
// table: row 30, ten Dot of Bamboo Stick for three Azure Shards, no condition,
// unlimited. The client draws the row from its own table, so the same row ships
// as a silent OTA table patch.
type ShopItemOverlay struct {
	ID        int64 `json:"id"`
	GiftID    int64 `json:"gift_id"`
	Price     int64 `json:"price"`
	BuyLimit  int64 `json:"buy_limit"`
	Type      int64 `json:"type"`
	Condition int64 `json:"condition"`
}

const (
	ShopItemOverlayID    int64 = 30
	ShopItemOverlayGift  int64 = 90009206
	ShopItemOverlayPrice int64 = 3
	ShopItemOverlayItem  int64 = 60001129
	ShopItemOverlayNum   int64 = 10
)

// SweepEvent is one zhuge_sweep_event row.
type SweepEvent struct {
	ID           int64 `json:"id"`
	Type         int64 `json:"type"`
	Rate         int64 `json:"rate"`
	IsObtainItem bool  `json:"is_obtain_item"`
}

// SweepCost is one zhuge_sweep_explore_cost range row.
type SweepCost struct {
	ID    int64 `json:"id"`
	Range int64 `json:"range"`
	Cost  int64 `json:"cost"`
}

// Summon is one summon.lua 26/27/32 row.
type Summon struct {
	Type        int64   `json:"type"`
	Name        string  `json:"name"`
	CostType    int64   `json:"cost_type"`
	SummonItem  int64   `json:"summon_item"`
	SummonNums  []int64 `json:"summon_nums"`
	NormalPool  int64   `json:"normal_pool"`
	SuperPool   int64   `json:"super_pool"`
	SpecialPool int64   `json:"special_pool"`
	RateStep    int64   `json:"rate_step"`
}

// GiftItem is one item line inside a gift.
type GiftItem struct {
	ItemID  int64 `json:"item_id"`
	ItemNum int64 `json:"item_num"`
}

// Gift is one referenced gift row.
type Gift struct {
	ID    int64      `json:"id"`
	Items []GiftItem `json:"items"`
	Drops int64      `json:"drops"`
}

// DropboxRow is one dropbox.lua roll line.
type DropboxRow struct {
	ID      int64 `json:"id"`
	ItemID  int64 `json:"item_id"`
	ItemNum int64 `json:"item_num"`
	Rate    int64 `json:"rate"`
}

// BoxOverlay is the §7 named policy row added to a client pool.
type BoxOverlay struct {
	Dropbox   int64 `json:"dropbox"`
	ItemID    int64 `json:"item_id"`
	ItemNum   int64 `json:"item_num"`
	Weight    int64 `json:"weight"`
	BaseTotal int64 `json:"base_total"`
}

// Catalog is the immutable generated event 1109 content revision artefact.
type Catalog struct {
	Schema           int64                   `json:"schema_version"`
	Contract         string                  `json:"contract_id"`
	PolicyID         string                  `json:"policy_id"`
	PolicyVersion    int64                   `json:"policy_version"`
	ActivityID       int64                   `json:"activity_id"`
	DefaultDays      int64                   `json:"default_days"`
	LevelRequirement int64                   `json:"level_requirement"`
	Partners         []Partner               `json:"partners"`
	Pets             []Pet                   `json:"pets"`
	Skills           []Skill                 `json:"skills"`
	Block            Block                   `json:"block"`
	MazeEvents       []MazeEvent             `json:"maze_events"`
	Dialogs          []Dialog                `json:"dialogs"`
	Notes            []Note                  `json:"notes"`
	NoteMissions     []NoteMission           `json:"note_missions"`
	Shop             []ShopRow               `json:"shop"`
	ShopItems        []ShopItem              `json:"shop_items"`
	ShopItemOverlays []ShopItemOverlay       `json:"shop_item_overlays"`
	SweepEvents      []SweepEvent            `json:"sweep_events"`
	SweepCosts       []SweepCost             `json:"sweep_costs"`
	Summons          []Summon                `json:"summons"`
	Misc             map[string]string       `json:"misc"`
	Gifts            []Gift                  `json:"gifts"`
	Dropboxes        map[string][]DropboxRow `json:"dropboxes"`
	BoxOverlays      []BoxOverlay            `json:"box_overlays"`
}

var requiredMiscKeys = []string{
	"activity_zhuge_skip_1", "activity_zhuge_skip_2", "zhuge_block_max_num", "zhuge_block_min_num",
	"zhuge_box_part_item", "zhuge_forest_bag_max_num", "zhuge_forest_cost", "zhuge_forest_helper_cost",
	"zhuge_forest_helper_pet_cost", "zhuge_forest_map_param1", "zhuge_forest_map_param2",
	"zhuge_forest_partner_num", "zhuge_forest_pet_num", "zhuge_forest_sweep_base_num",
	"zhuge_forest_sweep_gift", "zhuge_forest_sweep_gift1", "zhuge_forest_sweep_gift2",
	"zhuge_forest_sweep_gift3", "zhuge_max_energy", "zhuge_note_charge", "zhuge_recover_energy",
	"zhuge_recover_energy_cost", "zhuge_recover_energy_item", "zhuge_teleport_battle",
	"zhuge_teleport_gift", "zhuge_teleport_hp", "zhuge_teleport_item", "zhuge_teleport_max_damage",
}

// Validate checks the fixed catalogue shape the contract pins.
func (c Catalog) Validate() error {
	if c.Schema != 1 || c.Contract != ContractID || c.PolicyID != PolicyID || c.PolicyVersion != PolicyVersion ||
		c.ActivityID != ActivityID || c.DefaultDays != DefaultDays || c.LevelRequirement != LevelRequirement {
		return errors.New("zhuge catalog envelope")
	}
	if err := c.validateRoster(); err != nil {
		return err
	}
	if err := c.validateDialogues(); err != nil {
		return err
	}
	if err := c.validateNotes(); err != nil {
		return err
	}
	if err := c.validateRows(); err != nil {
		return err
	}
	for _, key := range requiredMiscKeys {
		if _, present := c.Misc[key]; !present {
			return fmt.Errorf("zhuge catalog misc key %q", key)
		}
	}
	if c.Misc["zhuge_max_energy"] != strconv.Itoa(MaxEnergy) || c.Misc["zhuge_recover_energy"] != strconv.Itoa(RecoverUnits) ||
		c.Misc["zhuge_block_min_num"] != strconv.Itoa(BlockCount) || c.Misc["zhuge_block_max_num"] != strconv.Itoa(BlockCount) ||
		c.Misc["zhuge_recover_energy_item"] != strconv.FormatInt(RecoverItem, 10) || c.Misc["zhuge_box_part_item"] != strconv.FormatInt(NotebookItem, 10) {
		return errors.New("zhuge catalog daily counter")
	}
	if err := c.validateSummons(); err != nil {
		return err
	}
	return c.validateReferences()
}

func (c Catalog) validateRoster() error {
	if len(c.Partners) != PartnerRows || len(c.Pets) != PetRows || len(c.Skills) != SkillRows {
		return fmt.Errorf("zhuge catalog roster rows %d/%d/%d", len(c.Partners), len(c.Pets), len(c.Skills))
	}
	skills := make(map[int64]Skill, len(c.Skills))
	for _, skill := range c.Skills {
		if skill.ID <= 0 || skill.Type < 1 || skill.Type > 7 || skill.Num <= 0 {
			return fmt.Errorf("zhuge catalog skill %d", skill.ID)
		}
		skills[skill.ID] = skill
	}
	previous := int64(0)
	for _, partner := range c.Partners {
		if partner.ID <= 0 || partner.ID <= previous || partner.AwakenID <= partner.ID {
			return fmt.Errorf("zhuge catalog partner %d", partner.ID)
		}
		if partner.SkillID != 0 {
			if _, present := skills[partner.SkillID]; !present {
				return fmt.Errorf("zhuge catalog partner %d skill %d", partner.ID, partner.SkillID)
			}
		}
		previous = partner.ID
	}
	previous = 0
	for _, pet := range c.Pets {
		if pet.ID <= 0 || pet.ID <= previous || pet.AwakenID <= pet.ID {
			return fmt.Errorf("zhuge catalog pet %d", pet.ID)
		}
		previous = pet.ID
	}
	return nil
}

func (c Catalog) validateDialogues() error {
	if c.Block.Range != BlockCount || len(c.Block.Points) != 7 || len(c.Block.Rates) != 7 {
		return errors.New("zhuge catalog block")
	}
	for index, point := range c.Block.Points {
		if point != int64(index+1) || c.Block.Rates[index] <= 0 {
			return fmt.Errorf("zhuge catalog block point %d", point)
		}
	}
	if len(c.MazeEvents) != MazeEventRows || len(c.Dialogs) != DialogRows {
		return fmt.Errorf("zhuge catalog dialogue rows %d/%d", len(c.MazeEvents), len(c.Dialogs))
	}
	dialogs := make(map[int64]Dialog, len(c.Dialogs))
	for _, dialog := range c.Dialogs {
		if dialog.ID <= 0 || dialog.ResultType < 0 || dialog.ResultType > 8 || dialog.SkillType < 0 || dialog.SkillType > 7 {
			return fmt.Errorf("zhuge catalog dialog %d", dialog.ID)
		}
		if _, duplicate := dialogs[dialog.ID]; duplicate {
			return fmt.Errorf("zhuge catalog dialog duplicate %d", dialog.ID)
		}
		dialogs[dialog.ID] = dialog
	}
	rate := int64(0)
	previous := int64(0)
	for _, event := range c.MazeEvents {
		if event.ID <= previous || event.Rate <= 0 || len(event.Dialogs) != 2 {
			return fmt.Errorf("zhuge catalog maze event %d", event.ID)
		}
		for _, dialogID := range event.Dialogs {
			if _, present := dialogs[dialogID]; !present {
				return fmt.Errorf("zhuge catalog maze event %d dialog %d", event.ID, dialogID)
			}
		}
		rate += event.Rate
		previous = event.ID
	}
	if rate != 10000 {
		return fmt.Errorf("zhuge catalog maze rate %d", rate)
	}
	for _, dialog := range c.Dialogs {
		branch := len(dialog.Next) > 0 && dialog.Next[0] != -1
		if branch {
			if len(dialog.Next) != len(dialog.CoinRates) || len(dialog.Next) < 1 {
				return fmt.Errorf("zhuge catalog dialog branch %d", dialog.ID)
			}
			for index, nextID := range dialog.Next {
				if _, present := dialogs[nextID]; !present || dialog.CoinRates[index] <= 0 {
					return fmt.Errorf("zhuge catalog dialog branch %d next %d", dialog.ID, nextID)
				}
			}
		}
	}
	return nil
}

func (c Catalog) validateNotes() error {
	if len(c.Notes) != NoteRows || len(c.NoteMissions) != NoteMissionRows {
		return fmt.Errorf("zhuge catalog note rows %d/%d", len(c.Notes), len(c.NoteMissions))
	}
	for _, note := range c.Notes {
		if note.ID <= 0 || (note.Type != 1 && note.Type != 2) || note.Rate <= 0 || len(note.GiftIDs) == 0 {
			return fmt.Errorf("zhuge catalog note %d", note.ID)
		}
	}
	for _, mission := range c.NoteMissions {
		if mission.ID <= 0 || len(mission.Req) != DefaultDays {
			return fmt.Errorf("zhuge catalog note mission %d", mission.ID)
		}
		for _, requirement := range mission.Req {
			if requirement < 0 {
				return fmt.Errorf("zhuge catalog note mission %d requirement", mission.ID)
			}
		}
	}
	return nil
}

func (c Catalog) validateRows() error {
	if len(c.Shop) != ShopRows || len(c.ShopItems) != ShopItemRows || len(c.SweepEvents) != SweepEventRows || len(c.SweepCosts) != SweepCostRows {
		return fmt.Errorf("zhuge catalog row counts %d/%d/%d/%d", len(c.Shop), len(c.ShopItems), len(c.SweepEvents), len(c.SweepCosts))
	}
	for _, row := range c.Shop {
		if row.ID <= 0 || row.Cost <= 0 || len(row.Types) == 0 || len(row.Types) != len(row.Values) {
			return fmt.Errorf("zhuge catalog shop %d", row.ID)
		}
	}
	for _, item := range c.ShopItems {
		if item.ID <= 0 || item.GiftID <= 0 || item.Price <= 0 || item.BuyLimit == 0 || item.BuyLimit < -1 {
			return fmt.Errorf("zhuge catalog shop item %d", item.ID)
		}
	}
	for _, event := range c.SweepEvents {
		if event.ID <= 0 || event.Type < 1 || event.Type > 4 || event.Rate <= 0 {
			return fmt.Errorf("zhuge catalog sweep event %d", event.ID)
		}
	}
	previous := int64(0)
	for _, cost := range c.SweepCosts {
		if cost.ID <= 0 || cost.Range <= previous || cost.Cost <= 0 {
			return fmt.Errorf("zhuge catalog sweep cost %d", cost.ID)
		}
		previous = cost.Range
	}
	return nil
}

func (c Catalog) validateSummons() error {
	if len(c.Summons) != 3 {
		return fmt.Errorf("zhuge catalog summon rows %d", len(c.Summons))
	}
	for _, summon := range c.Summons {
		switch summon.Type {
		case 26, 27, 32:
		default:
			return fmt.Errorf("zhuge catalog summon type %d", summon.Type)
		}
		if summon.SummonItem != NotebookItem || len(summon.SummonNums) != 2 || summon.SummonNums[0] != 1 || summon.SummonNums[1] != 10 ||
			summon.NormalPool <= 0 || summon.SuperPool <= 0 || summon.RateStep <= 0 {
			return fmt.Errorf("zhuge catalog summon %d", summon.Type)
		}
	}
	return nil
}

func (c Catalog) validateReferences() error {
	gifts := make(map[int64]Gift, len(c.Gifts))
	for _, gift := range c.Gifts {
		if gift.ID <= 0 {
			return errors.New("zhuge catalog gift id")
		}
		gifts[gift.ID] = gift
	}
	for _, note := range c.Notes {
		for _, giftID := range note.GiftIDs {
			if _, present := gifts[giftID]; !present {
				return fmt.Errorf("zhuge catalog note %d gift %d", note.ID, giftID)
			}
		}
	}
	for _, item := range c.ShopItems {
		if _, present := gifts[item.GiftID]; !present {
			return fmt.Errorf("zhuge catalog shop item %d gift %d", item.ID, item.GiftID)
		}
	}
	if len(c.ShopItemOverlays) != 1 {
		return errors.New("zhuge catalog shop item overlay")
	}
	shopOverlay := c.ShopItemOverlays[0]
	if shopOverlay.ID != ShopItemOverlayID || shopOverlay.GiftID != ShopItemOverlayGift || shopOverlay.Price != ShopItemOverlayPrice || shopOverlay.BuyLimit != -1 || shopOverlay.Type != 1 || shopOverlay.Condition != 0 {
		return errors.New("zhuge catalog shop item overlay identity")
	}
	foundShopOverlay := false
	for _, item := range c.ShopItems {
		if item.ID != shopOverlay.ID {
			continue
		}
		if item.GiftID != shopOverlay.GiftID || item.Price != shopOverlay.Price || item.BuyLimit != shopOverlay.BuyLimit || item.Type != shopOverlay.Type || item.Condition != shopOverlay.Condition {
			return errors.New("zhuge catalog shop item overlay row")
		}
		foundShopOverlay = true
	}
	if !foundShopOverlay {
		return errors.New("zhuge catalog shop item overlay missing")
	}
	overlayGift, present := gifts[shopOverlay.GiftID]
	if !present || overlayGift.Drops != 0 || len(overlayGift.Items) != 1 || overlayGift.Items[0].ItemID != ShopItemOverlayItem || overlayGift.Items[0].ItemNum != ShopItemOverlayNum {
		return errors.New("zhuge catalog shop item overlay gift")
	}
	for _, dialog := range c.Dialogs {
		if dialog.ResultType == 4 {
			if _, present := gifts[dialog.ResultNum]; !present {
				return fmt.Errorf("zhuge catalog dialog %d award %d", dialog.ID, dialog.ResultNum)
			}
		}
	}
	pools := make(map[int64][]DropboxRow, len(c.Dropboxes))
	for key, rows := range c.Dropboxes {
		id, err := strconv.ParseInt(key, 10, 64)
		if err != nil || id <= 0 || len(rows) == 0 {
			return fmt.Errorf("zhuge catalog dropbox %q", key)
		}
		for _, row := range rows {
			if row.ID <= 0 || row.ItemID <= 0 || row.ItemNum <= 0 || row.Rate <= 0 {
				return fmt.Errorf("zhuge catalog dropbox %s row %d", key, row.ID)
			}
		}
		pools[id] = rows
	}
	for _, gift := range c.Gifts {
		if gift.Drops == 0 {
			continue
		}
		if _, present := pools[gift.Drops]; !present {
			return fmt.Errorf("zhuge catalog gift %d dropbox %d", gift.ID, gift.Drops)
		}
	}
	for _, summon := range c.Summons {
		if _, present := pools[summon.NormalPool]; !present {
			return fmt.Errorf("zhuge catalog summon %d normal pool", summon.Type)
		}
		if _, present := pools[summon.SuperPool]; !present {
			return fmt.Errorf("zhuge catalog summon %d super pool", summon.Type)
		}
	}
	if len(c.BoxOverlays) != 1 {
		return errors.New("zhuge catalog box overlay")
	}
	overlay := c.BoxOverlays[0]
	if overlay.Dropbox != 580032 || overlay.ItemID != 60001129 || overlay.ItemNum != 3 || overlay.BaseTotal <= 0 {
		return errors.New("zhuge catalog box overlay identity")
	}
	want := (overlay.BaseTotal*3 + 3) / 7
	if overlay.Weight != want {
		return fmt.Errorf("zhuge catalog box overlay weight %d want %d", overlay.Weight, want)
	}
	rows, present := pools[overlay.Dropbox]
	if !present {
		return errors.New("zhuge catalog box overlay pool")
	}
	found := false
	base := int64(0)
	for _, row := range rows {
		if row.ItemID == overlay.ItemID && row.ItemNum == overlay.ItemNum {
			if row.Rate != overlay.Weight {
				return errors.New("zhuge catalog box overlay row weight")
			}
			found = true
			continue
		}
		base += row.Rate
	}
	if !found || base != overlay.BaseTotal {
		return errors.New("zhuge catalog box overlay row")
	}
	return nil
}

// MiscInt reads one numeric misc value.
func (c Catalog) MiscInt(key string) (int64, error) {
	value, present := c.Misc[key]
	if !present {
		return 0, fmt.Errorf("zhuge catalog misc key %q", key)
	}
	return strconv.ParseInt(value, 10, 64)
}

// MiscPipes reads one pipe-separated misc integer vector.
func (c Catalog) MiscPipes(key string) ([]int64, error) {
	value, present := c.Misc[key]
	if !present || value == "" {
		return nil, fmt.Errorf("zhuge catalog misc key %q", key)
	}
	parts := strings.Split(value, "|")
	out := make([]int64, 0, len(parts))
	for _, part := range parts {
		number, err := strconv.ParseInt(part, 10, 64)
		if err != nil {
			return nil, err
		}
		out = append(out, number)
	}
	return out, nil
}

// PartnerByID resolves a base or awakened partner table id to its base row.
func (c Catalog) PartnerByID(id int64) (Partner, bool) {
	for _, partner := range c.Partners {
		if partner.ID == id || partner.AwakenID == id {
			return partner, true
		}
	}
	return Partner{}, false
}

// PetByID resolves a base or awakened pet table id to its base row.
func (c Catalog) PetByID(id int64) (Pet, bool) {
	for _, pet := range c.Pets {
		if pet.ID == id || pet.AwakenID == id {
			return pet, true
		}
	}
	return Pet{}, false
}

// Skill reads one skill row.
func (c Catalog) Skill(id int64) (Skill, bool) {
	for _, skill := range c.Skills {
		if skill.ID == id {
			return skill, true
		}
	}
	return Skill{}, false
}

// PartnerSkill reads the skill of one partner's base id.
func (c Catalog) PartnerSkill(id int64) (Skill, bool) {
	partner, present := c.PartnerByID(id)
	if !present || partner.SkillID == 0 {
		return Skill{}, false
	}
	return c.Skill(partner.SkillID)
}

// MazeEvent reads one maze event.
func (c Catalog) MazeEvent(id int64) (MazeEvent, bool) {
	for _, event := range c.MazeEvents {
		if event.ID == id {
			return event, true
		}
	}
	return MazeEvent{}, false
}

// Dialog reads one dialog row.
func (c Catalog) Dialog(id int64) (Dialog, bool) {
	for _, dialog := range c.Dialogs {
		if dialog.ID == id {
			return dialog, true
		}
	}
	return Dialog{}, false
}

// Note reads one notebook task row.
func (c Catalog) Note(id int64) (Note, bool) {
	for _, note := range c.Notes {
		if note.ID == id {
			return note, true
		}
	}
	return Note{}, false
}

// ShopRow reads one forest item shop row by item id.
func (c Catalog) ShopRow(id int64) (ShopRow, bool) {
	for _, row := range c.Shop {
		if row.ID == id {
			return row, true
		}
	}
	return ShopRow{}, false
}

// ShopItem reads one azure-shard exchange row by its table id.
func (c Catalog) ShopItem(id int64) (ShopItem, bool) {
	for _, row := range c.ShopItems {
		if row.ID == id {
			return row, true
		}
	}
	return ShopItem{}, false
}

// Gift reads one gift row.
func (c Catalog) Gift(id int64) (Gift, bool) {
	for _, gift := range c.Gifts {
		if gift.ID == id {
			return gift, true
		}
	}
	return Gift{}, false
}

// Dropbox reads one pool.
func (c Catalog) Dropbox(id int64) ([]DropboxRow, bool) {
	rows, present := c.Dropboxes[strconv.FormatInt(id, 10)]
	return rows, present
}

// Summon reads one summon row.
func (c Catalog) Summon(kind int64) (Summon, bool) {
	for _, summon := range c.Summons {
		if summon.Type == kind {
			return summon, true
		}
	}
	return Summon{}, false
}

// SpyCost is the stepwise crystal sum of 2201: every integer k from
// current-1 down to goal pays the cost of the largest range <= k
// (ZhugeSweepExploreCostTable.lua:33-46).
func (c Catalog) SpyCost(current, goal int64) (int64, error) {
	if goal < 1 || current <= goal {
		return 0, errors.New("zhuge spy goal")
	}
	total := int64(0)
	for step := current - 1; step >= goal; step-- {
		cost := int64(0)
		for _, row := range c.SweepCosts {
			if row.Range <= step {
				cost = row.Cost
			}
		}
		if cost == 0 {
			return 0, errors.New("zhuge spy cost range")
		}
		total += cost
	}
	return total, nil
}

// BlockPointWeighted draws one cell cost from the block weights.
func BlockPointWeighted(block Block, roll int64) (int64, error) {
	total := int64(0)
	for _, rate := range block.Rates {
		if rate < 0 {
			return 0, errors.New("zhuge block rate")
		}
		total += rate
	}
	if total <= 0 || roll < 0 || roll >= total {
		return 0, errors.New("zhuge block roll")
	}
	for index, rate := range block.Rates {
		if roll < rate {
			return block.Points[index], nil
		}
		roll -= rate
	}
	return 0, errors.New("zhuge block roll")
}
