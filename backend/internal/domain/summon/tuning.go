package summon

import (
	"errors"
	"fmt"
	"strconv"
	"time"
)

// Tuning is the operator overlay (summon_tuning, written by the I11 operator
// tool): zero or empty fields keep I9_GACHA_PRIVATE_POLICY_V1. Pins replace the
// daily featured calendar while set.
type Tuning struct {
	Version           int64   `json:"version"`
	SmallSuperChance  int64   `json:"small_super_chance_per_10000"`
	MediumSuperChance int64   `json:"medium_super_chance_per_10000"`
	FeaturedChance    int64   `json:"medium_featured_chance_per_10000"`
	FeaturedPity      int64   `json:"medium_featured_pity_slots"`
	ExtensionWeight   int64   `json:"medium_extension_weight"`
	MediumFeatured    []int64 `json:"medium_featured_cohort"`
	MediumExtension   []int64 `json:"medium_extension_cohort"`
	SXCohort          []int64 `json:"sx_cohort"`
	Partner           int64   `json:"partner_id"`
	Pet               int64   `json:"pet_id"`
	// JuicePerPull is a pointer so the operator can set 0 (no juice); nil keeps the source policy.
	JuicePerPull *int64 `json:"juice_per_pull"`
	// The trading card rates follow the same rule: nil keeps the source policy and 0 disables the source.
	TradingCardSmallPerTwentyPulls *int64           `json:"trading_card_small_per_20_pulls"`
	TradingCardMediumPaidPerPull   *int64           `json:"trading_card_medium_paid_per_pull"`
	TradingCardTicketPerPull       *int64           `json:"trading_card_ticket_per_pull"`
	TradingCardMediumFreePerPull   *int64           `json:"trading_card_medium_free_per_pull"`
	TradingCardSXPerPull           *int64           `json:"trading_card_sx_per_pull"`
	TradingCardMagicPerPull        *int64           `json:"trading_card_magic_per_pull"`
	TradingCardGachaponPerPull     *int64           `json:"trading_card_gachapon_per_pull"`
	Main                           []int64          `json:"main_ids"`
	Second                         []int64          `json:"second_ids"`
	SXClassWeights                 map[string]int64 `json:"sx_class_weights"`
	SXHotspotShare                 int64            `json:"sx_hotspot_share_per_10000"`
	SXHotspotPity                  int64            `json:"sx_hotspot_pity"`
	// D3 (CPO-15): the Medium featured sequence. Empty order is today's hash calendar.
	MediumFeaturedOrder         string  `json:"medium_featured_order"`
	MediumFeaturedSchedule      []int64 `json:"medium_featured_schedule"`
	MediumFeaturedScheduleStart string  `json:"medium_featured_schedule_start"`
	// D4 (CPO-15): tiered rates by pull size. Zero chance keeps the single value.
	SmallTenSuperChance     int64            `json:"small_ten_super_chance_per_10000"`
	MediumTenSuperChance    int64            `json:"medium_ten_super_chance_per_10000"`
	MediumTenFeaturedChance int64            `json:"medium_ten_featured_chance_per_10000"`
	HeroStarWeights         map[string]int64 `json:"hero_star_weights"`
	TenHeroStarWeights      map[string]int64 `json:"ten_hero_star_weights"`
	SmallTenGuarantee       string           `json:"small_ten_guarantee"`
	MediumTenGuarantee      string           `json:"medium_ten_guarantee"`
	MagicFragmentWeights    map[string]int64 `json:"magic_fragment_weights"`
	// D1 (CPO-15): the paid pull costs. Zero or absent keeps the source
	// button's amount; the debit currency stays the source one.
	SmallSingleCost  int64 `json:"small_single_cost"`
	SmallTenCost     int64 `json:"small_ten_cost"`
	MediumSingleCost int64 `json:"medium_single_cost"`
	MediumTenCost    int64 `json:"medium_ten_cost"`
	SXSingleCost     int64 `json:"sx_single_cost"`
	MagicSingleCost  int64 `json:"magic_single_cost"`
	MagicTenCost     int64 `json:"magic_ten_cost"`
}

var errTuning = errors.New("summon: operator tuning")

// MaxJuicePerPull bounds the overlay so a typo cannot flood backpacks (a 100-pull Small purchase pays 100 x this).
const MaxJuicePerPull = 100

// MaxTradingCardPerPull bounds each trading card rate the same way.
const MaxTradingCardPerPull = 100

// MaxPullCost bounds a D1 pull cost so a typo cannot charge a fortune.
const MaxPullCost = 1_000_000

// ValidateTuningDocument is the operator writer's strict gate: version 1 plus
// the bounds no catalog is needed for. Hero ids and cohort sizes need the
// compiled catalog, so Tune still rejects them on the gameplay read.
func ValidateTuningDocument(t Tuning) error {
	if t.Version != 1 {
		return errTuning
	}
	return validateTuningValues(t)
}

// validateTuningValues is shared by Tune and the operator writer, so a stored
// document never carries a value the gameplay read would reject.
func validateTuningValues(t Tuning) error {
	for _, chance := range []int64{t.SmallSuperChance, t.MediumSuperChance, t.FeaturedChance, t.SXHotspotShare, t.SmallTenSuperChance, t.MediumTenSuperChance, t.MediumTenFeaturedChance} {
		if chance < 0 || chance > 10000 {
			return errTuning
		}
	}
	if !validFeaturedOrder(t.MediumFeaturedOrder) {
		return errTuning
	}
	if len(t.MediumFeaturedSchedule) > maxFeaturedSchedule {
		return errTuning
	}
	for _, id := range t.MediumFeaturedSchedule {
		if id <= 0 {
			return errTuning
		}
	}
	if t.MediumFeaturedOrder == "manual" && len(t.MediumFeaturedSchedule) == 0 {
		return errTuning
	}
	if t.MediumFeaturedScheduleStart != "" {
		if _, err := time.Parse(scheduleDateLayout, t.MediumFeaturedScheduleStart); err != nil {
			return errTuning
		}
	}
	if (t.MediumFeaturedOrder == "manual" || t.MediumFeaturedOrder == "shuffle") && t.MediumFeaturedScheduleStart == "" {
		return errTuning
	}
	if !validTenGuarantee(t.SmallTenGuarantee) || !validTenGuarantee(t.MediumTenGuarantee) {
		return errTuning
	}
	if t.HeroStarWeights != nil && validStarWeights(t.HeroStarWeights) != nil {
		return errTuning
	}
	if t.TenHeroStarWeights != nil && validStarWeights(t.TenHeroStarWeights) != nil {
		return errTuning
	}
	if t.MagicFragmentWeights != nil && validMagicWeights(t.MagicFragmentWeights) != nil {
		return errTuning
	}
	if t.FeaturedPity < 0 || t.ExtensionWeight < 0 || t.SXHotspotPity < 0 || (t.JuicePerPull != nil && (*t.JuicePerPull < 0 || *t.JuicePerPull > MaxJuicePerPull)) {
		return errTuning
	}
	for _, rate := range []*int64{t.TradingCardSmallPerTwentyPulls, t.TradingCardMediumPaidPerPull, t.TradingCardTicketPerPull, t.TradingCardMediumFreePerPull, t.TradingCardSXPerPull, t.TradingCardMagicPerPull, t.TradingCardGachaponPerPull} {
		if rate != nil && (*rate < 0 || *rate > MaxTradingCardPerPull) {
			return errTuning
		}
	}
	for _, cost := range []int64{t.SmallSingleCost, t.SmallTenCost, t.MediumSingleCost, t.MediumTenCost, t.SXSingleCost, t.MagicSingleCost, t.MagicTenCost} {
		if cost < 0 || cost > MaxPullCost {
			return errTuning
		}
	}
	if t.SXClassWeights != nil && validClassWeights(t.SXClassWeights) != nil {
		return errTuning
	}
	return nil
}

// Tune returns the catalog with t applied; a rejected overlay leaves the source policy in force for the caller to report.
func (c Catalog) Tune(t Tuning) (Catalog, error) {
	if err := validateTuningValues(t); err != nil {
		return c, err
	}
	p := c.Policy
	p.Classic.Small.SuperChance = override(p.Classic.Small.SuperChance, t.SmallSuperChance)
	p.Classic.Medium.SuperChance = override(p.Classic.Medium.SuperChance, t.MediumSuperChance)
	p.Classic.MediumFeatured.Chance = override(p.Classic.MediumFeatured.Chance, t.FeaturedChance)
	p.Classic.MediumFeatured.Pity = override(p.Classic.MediumFeatured.Pity, t.FeaturedPity)
	p.Classic.ExtensionWeight = override(p.Classic.ExtensionWeight, t.ExtensionWeight)
	p.Cohorts.MediumFeatured = overrideIDs(p.Cohorts.MediumFeatured, t.MediumFeatured)
	p.Cohorts.MediumExtension = overrideIDs(p.Cohorts.MediumExtension, t.MediumExtension)
	p.Cohorts.SX = overrideIDs(p.Cohorts.SX, t.SXCohort)
	p.SX.HotspotShare = override(p.SX.HotspotShare, t.SXHotspotShare)
	p.SX.HotspotPity = override(p.SX.HotspotPity, t.SXHotspotPity)
	if t.SXClassWeights != nil {
		p.SX.ClassWeights = t.SXClassWeights
	}
	if t.JuicePerPull != nil {
		p.Juice.PerPull = *t.JuicePerPull
	}
	p.TradingCard.SmallPerTwentyPulls = overridePointer(p.TradingCard.SmallPerTwentyPulls, t.TradingCardSmallPerTwentyPulls)
	p.TradingCard.MediumPaidPerPull = overridePointer(p.TradingCard.MediumPaidPerPull, t.TradingCardMediumPaidPerPull)
	p.TradingCard.TicketPerPull = overridePointer(p.TradingCard.TicketPerPull, t.TradingCardTicketPerPull)
	p.TradingCard.MediumFreePerPull = overridePointer(p.TradingCard.MediumFreePerPull, t.TradingCardMediumFreePerPull)
	p.TradingCard.SXPerPull = overridePointer(p.TradingCard.SXPerPull, t.TradingCardSXPerPull)
	p.TradingCard.MagicPerPull = overridePointer(p.TradingCard.MagicPerPull, t.TradingCardMagicPerPull)
	p.TradingCard.GachaponPerPull = overridePointer(p.TradingCard.GachaponPerPull, t.TradingCardGachaponPerPull)
	if err := c.summonable([]int64{t.Partner, t.Pet}, false); err != nil {
		return c, err
	}
	if err := c.summonableStrict(p.Cohorts.MediumFeatured, false); err != nil {
		return c, err
	}
	if err := c.summonableStrict(p.Cohorts.MediumExtension, false); err != nil {
		return c, err
	}
	if err := c.summonableStrict(p.Cohorts.SX, true); err != nil {
		return c, err
	}
	if err := c.validateFeaturedSchedule(t.MediumFeaturedSchedule, p.Cohorts.MediumFeatured); err != nil {
		return c, err
	}
	if err := c.validateMagicFragmentWeights(t.MagicFragmentWeights); err != nil {
		return c, err
	}
	if distinctIDs(p.Cohorts.SX) < 5 || distinctIDs(p.Cohorts.MediumFeatured) < 2 {
		return c, errTuning
	}
	if len(t.Main) > 0 || len(t.Second) > 0 {
		if err := c.summonableStrict(t.Main, true); err != nil {
			return c, err
		}
		if err := c.summonableStrict(t.Second, true); err != nil {
			return c, err
		}
		if distinctIDs(t.Main) != len(t.Main) || distinctIDs(t.Second) != len(t.Second) {
			return c, errTuning
		}
	}
	if (len(t.Main) > 0 || len(t.Second) > 0) && (len(t.Main) != 2 || len(t.Second) != 3) {
		return c, errTuning
	}
	c.Policy, c.tuning = p, t
	c.Buttons = tunedButtons(c.Buttons, t)
	return c, nil
}

// tunedButtons applies the D1 pull costs to a copy of the source rows: zero
// keeps the source amount and a row keeps the currency it already debits.
func tunedButtons(buttons []Button, tuning Tuning) []Button {
	tuned := append([]Button(nil), buttons...)
	for index := range tuned {
		cost := pullCost(tuning, tuned[index])
		if cost <= 0 {
			continue
		}
		if tuned[index].Mana > 0 {
			tuned[index].Mana = cost
			continue
		}
		if tuned[index].Crystal > 0 {
			tuned[index].Crystal = cost
		}
	}
	return tuned
}

// pullCost maps one button to its D1 field; the 100-pull Small button and the
// ticket rows keep their source cost, which the two-field shape cannot express.
func pullCost(tuning Tuning, button Button) int64 {
	switch button.Family {
	case Small:
		if button.Free {
			return 0
		}
		if button.Pulls == 1 {
			return tuning.SmallSingleCost
		}
		if button.Pulls == 10 {
			return tuning.SmallTenCost
		}
	case MediumPaid:
		if button.Pulls == 1 {
			return tuning.MediumSingleCost
		}
		if button.Pulls == 10 {
			return tuning.MediumTenCost
		}
	case SX:
		return tuning.SXSingleCost
	case Magic:
		if button.Pulls == 1 {
			return tuning.MagicSingleCost
		}
		if button.Pulls == 10 {
			return tuning.MagicTenCost
		}
	}
	return 0
}

// summonable accepts the optional Partner/Pet scalars, where zero means "keep the source".
func (c *Catalog) summonable(ids []int64, sx bool) error {
	for _, id := range ids {
		if id == 0 {
			continue
		}
		if err := c.summonableID(id, sx); err != nil {
			return err
		}
	}
	return nil
}

// summonableStrict checks a replacement list: every entry must be a positive,
// summonable ID, so an operator overlay cannot pin zero or unknown heroes.
func (c *Catalog) summonableStrict(ids []int64, sx bool) error {
	for _, id := range ids {
		if id <= 0 {
			return fmt.Errorf("%w: hero %d", errTuning, id)
		}
		if err := c.summonableID(id, sx); err != nil {
			return err
		}
	}
	return nil
}

func (c *Catalog) summonableID(id int64, sx bool) error {
	h, ok := c.heroes[id]
	if _, err := c.Fragments(id); !ok || err != nil || (sx && !h.SX) {
		return fmt.Errorf("%w: hero %d", errTuning, id)
	}
	return nil
}

func distinctIDs(ids []int64) int {
	seen := make(map[int64]struct{}, len(ids))
	for _, id := range ids {
		seen[id] = struct{}{}
	}
	return len(seen)
}

// overridePointer applies an optional overlay value; nil keeps the source and 0 disables.
func overridePointer(source int64, tuned *int64) int64 {
	if tuned == nil {
		return source
	}
	return *tuned
}

func override(source, tuned int64) int64 {
	if tuned == 0 {
		return source
	}
	return tuned
}

func overrideIDs(source, tuned []int64) []int64 {
	if len(tuned) == 0 {
		return source
	}
	return tuned
}

const (
	maxFeaturedSchedule = 60
	scheduleDateLayout  = "2006-01-02"
)

func validFeaturedOrder(order string) bool {
	switch order {
	case "", "hash", "manual", "shuffle":
		return true
	}
	return false
}

func validTenGuarantee(value string) bool {
	switch value {
	case "", HeroKind, ItemKind, "none":
		return true
	}
	return false
}

func validStarWeights(weights map[string]int64) error {
	if len(weights) != 3 {
		return fmt.Errorf("%w: star weight keys", errTuning)
	}
	total := int64(0)
	for _, key := range []string{"1", "2", "3"} {
		weight, ok := weights[key]
		if !ok || weight < 0 || weight > 10000 {
			return fmt.Errorf("%w: star weight %s", errTuning, key)
		}
		total += weight
	}
	if total != 10000 {
		return fmt.Errorf("%w: star weight sum", errTuning)
	}
	return nil
}

func validMagicWeights(weights map[string]int64) error {
	if len(weights) == 0 {
		return fmt.Errorf("%w: magic weights", errTuning)
	}
	total := int64(0)
	for key, weight := range weights {
		count, err := strconv.ParseInt(key, 10, 64)
		if err != nil || count <= 0 || weight < 0 || weight > 10000 {
			return fmt.Errorf("%w: magic weight %s", errTuning, key)
		}
		total += weight
	}
	if total != 10000 {
		return fmt.Errorf("%w: magic weight sum", errTuning)
	}
	return nil
}

func (c *Catalog) validateFeaturedSchedule(schedule, cohort []int64) error {
	if len(schedule) == 0 {
		return nil
	}
	members := make(map[int64]struct{}, len(cohort))
	for _, id := range cohort {
		members[id] = struct{}{}
	}
	for _, id := range schedule {
		if _, ok := members[id]; !ok {
			return fmt.Errorf("%w: featured schedule hero %d", errTuning, id)
		}
	}
	return nil
}

func (c *Catalog) validateMagicFragmentWeights(weights map[string]int64) error {
	if weights == nil {
		return nil
	}
	source := make(map[string]struct{}, len(c.MagicRates))
	for _, rate := range c.MagicRates {
		source[strconv.FormatInt(rate[0], 10)] = struct{}{}
	}
	if len(source) != len(weights) {
		return fmt.Errorf("%w: magic weight keys", errTuning)
	}
	for key := range weights {
		if _, ok := source[key]; !ok {
			return fmt.Errorf("%w: magic weight key %s", errTuning, key)
		}
	}
	return nil
}
