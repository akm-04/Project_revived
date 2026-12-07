package lvbu

import (
	"errors"
	"fmt"

	cd "gxb.local/backend/v2/internal/domain/combat"
)

// Cost is the material debit a transition asks the service to apply through the
// I5 debit seam.
type Cost struct {
	Crystal  int64
	LvbuCoin int64
	Items    []ItemCost
}

// ItemCost is one stack item a transition debits through I5.
type ItemCost struct {
	ItemID int64
	Amount int64
}

// Grant is one positive grant the transition asks the service to settle: a
// scalar currency or one stack item line.
type Grant struct {
	ResourceKey string
	ItemID      int64
	Amount      int64
}

// HeroAward is one hero entity the service materializes through the Character
// owner. The client item table marks a gift line with item type -1 when the id
// names a hero (gift.lua 99000015 = 10001181); the transition never settles it
// as a stack item.
type HeroAward struct {
	TableID int64
	// AwardIndex is the reply awards[] row the service fills, or -1 when the
	// hero is the reply's full partner_info object.
	AwardIndex int
	// RefuseWhenOwned refuses the whole tap for an owned hero (1429); a gift
	// hero line pays the hero's fragments instead.
	RefuseWhenOwned bool
	// ReplyKey receives the full hero object (1429 "partner_info").
	ReplyKey string
}

// Result is one pure transition: the next state, its cost, its grants and the
// exact stock reply fields.
type Result struct {
	State      State
	Cost       Cost
	Grants     []Grant
	HeroAwards []HeroAward
	Reply      map[string]any
}

// RandomTeam is MID 1424: roll five pools of three heroes, free while the
// daily free change remains, else 200 crystal (R1083-15).
func RandomTeam(state State, catalog Catalog, stream *cd.Stream) (Result, error) {
	if stream == nil {
		return Result{}, ErrUnavailable
	}
	ids, err := rollTeam(catalog, stream)
	if err != nil {
		return Result{}, err
	}
	out := Clone(state)
	out.RandomIDs = ids
	out.CurSelect = nil
	// A list, not a pipe string: LvbuFestival.buyAndSelectTeam hands it to
	// lvbu_select_hero, which indexes it (LvbuSelectHeroWindow.lua:305).
	result := Result{State: out, Reply: map[string]any{"partner_ids": ids}}
	if out.FreeChangeTimes > 0 {
		out.FreeChangeTimes--
		result.State = out
		result.Reply["free_change_times"] = out.FreeChangeTimes
		return result, nil
	}
	result.Cost.Crystal = mustPrice(catalog, "lvbu_team_change")
	result.Reply["free_change_times"] = out.FreeChangeTimes
	return result, nil
}

// SetTeam is MID 1425: exactly five distinct candidates become the team.
func SetTeam(state State, team []int64) (Result, error) {
	if err := requireCandidates(state, team, TeamSize, TeamSize); err != nil {
		return Result{}, err
	}
	out := Clone(state)
	out.PartnerIDs = append([]int64(nil), team...)
	out.CurSelect = append([]int64(nil), team...)
	out.RandomIDs = nil
	return Result{State: out, Reply: map[string]any{
		"partner_ids": FormatPipeIDs(out.PartnerIDs),
		"cur_select":  FormatPipeIDs(out.CurSelect),
		"random_ids":  FormatPipeIDs(out.RandomIDs),
	}}, nil
}

// SetCurrentHero is MID 1434: the growing selection, a subset of the rolled
// candidates.
func SetCurrentHero(state State, team []int64) (Result, error) {
	if err := requireCandidates(state, team, 0, TeamSize); err != nil {
		return Result{}, err
	}
	out := Clone(state)
	out.CurSelect = append([]int64(nil), team...)
	return Result{State: out, Reply: map[string]any{}}, nil
}

// GiveUpTeam is MID 1435: clear the selection and the rolled candidates.
func GiveUpTeam(state State) (Result, error) {
	out := Clone(state)
	out.CurSelect = nil
	out.RandomIDs = nil
	return Result{State: out, Reply: map[string]any{
		"cur_select": FormatPipeIDs(out.CurSelect),
		"random_ids": FormatPipeIDs(out.RandomIDs),
	}}, nil
}

// ShowRule is MID 1536: the first entry of the day marks daily_enter.
func ShowRule(state State) (Result, error) {
	out := Clone(state)
	out.DailyEnter = 1
	return Result{State: out, Reply: map[string]any{}}, nil
}

// BuyWalk is MID 1427: only at walk 0, 200 crystal refills the daily walk.
func BuyWalk(state State, catalog Catalog) (Result, error) {
	if state.Walk != 0 {
		return Result{}, fmt.Errorf("%w: walk is not empty", ErrRefused)
	}
	out := Clone(state)
	out.Walk = DailyWalk
	return Result{State: out, Cost: Cost{Crystal: mustPrice(catalog, "lvbu_walk_buy")}, Reply: map[string]any{"walk": out.Walk}}, nil
}

// GoForward is MID 1426: one successful tap spends a walk, applies the current
// event row, then advances to next_id; the final node sets campaign_id -1.
// A failed tap changes nothing (R1083-01). A negative dollars row is a loss
// the tap debits as min(lvbuCoin, -dollars): a short balance never refuses the
// forward move (lead decision for the L1 follow-up).
func GoForward(state State, catalog Catalog, campaignID, eventID, success, lvbuCoin int64, stream *cd.Stream) (Result, error) {
	if success != 0 && success != 1 {
		return Result{}, ErrInvalid
	}
	if state.Walk <= 0 {
		return Result{}, fmt.Errorf("%w: no walk left", ErrRefused)
	}
	if campaignID != state.CampaignID || eventID != state.EventID {
		return Result{}, fmt.Errorf("%w: the campaign position moved", ErrRefused)
	}
	if state.CampaignID < 0 || state.CampaignID >= int64(len(catalog.Campaign)) {
		return Result{}, fmt.Errorf("%w: campaign finished", ErrRefused)
	}
	if success == 0 {
		return Result{State: state, Reply: forwardReply(state)}, nil
	}
	node := catalog.Campaign[state.CampaignID]
	if node.EventID != state.EventID {
		return Result{}, fmt.Errorf("%w: campaign event", ErrUnavailable)
	}
	row, found, err := rollEvent(catalog, node.EventID, stream)
	if err != nil {
		return Result{}, err
	}
	if !found && node.EventID != 0 {
		return Result{}, fmt.Errorf("%w: event %d has no row", ErrUnavailable, node.EventID)
	}
	out := Clone(state)
	out.Walk = clampWalk(out.Walk - 1 + row.Walk)
	result := Result{State: out, Reply: nil}
	if row.Dollars > 0 {
		result.Grants = append(result.Grants, Grant{ResourceKey: "lvbu_coin", Amount: row.Dollars})
	}
	if row.Dollars < 0 {
		result.Cost.LvbuCoin = minInt64(lvbuCoin, -row.Dollars)
	}
	if node.NextID < 0 {
		out.CampaignID = -1
	} else {
		out.CampaignID = node.NextID
		out.EventID = catalog.Campaign[node.NextID].EventID
	}
	result.State = out
	result.Reply = forwardReply(out)
	return result, nil
}

func forwardReply(state State) map[string]any {
	return map[string]any{
		"campaign_id": state.CampaignID,
		"event_id":    state.EventID,
		"partner_ids": FormatPipeIDs(state.PartnerIDs),
		"status":      state.Status,
		"walk":        state.Walk,
	}
}

func clampWalk(walk int64) int64 {
	if walk < 0 {
		return 0
	}
	if walk > DailyWalk {
		return DailyWalk
	}
	return walk
}

func mustPrice(catalog Catalog, key string) int64 {
	value, err := catalog.MiscInt(key)
	if err != nil {
		return 0
	}
	return value
}

func requireCandidates(state State, team []int64, minimum, maximum int) error {
	if len(team) < minimum || len(team) > maximum || len(state.RandomIDs) == 0 {
		return fmt.Errorf("%w: the team size", ErrRefused)
	}
	candidates := make(map[int64]struct{}, len(state.RandomIDs))
	for _, id := range state.RandomIDs {
		candidates[id] = struct{}{}
	}
	seen := make(map[int64]struct{}, len(team))
	for _, id := range team {
		if _, found := candidates[id]; !found {
			return fmt.Errorf("%w: hero %d is not a candidate", ErrRefused, id)
		}
		if _, duplicate := seen[id]; duplicate {
			return fmt.Errorf("%w: duplicate hero %d", ErrRefused, id)
		}
		seen[id] = struct{}{}
	}
	return nil
}

// rollTeam is the 1424 five-groups-of-three roll over the client hero pool.
// The window offers one group per pick and refuses a claimed hero twice, so
// every group draws from the heroes no earlier pick claimed.
func rollTeam(catalog Catalog, stream *cd.Stream) ([]int64, error) {
	if stream == nil {
		return nil, ErrUnavailable
	}
	out := make([]int64, 0, RandomTeamSize)
	claimed := make(map[int64]struct{}, RandomTeamSize)
	for group := 0; group < TeamGroups; group++ {
		poolIndex, err := pickWeighted(stream, len(catalog.TeamSelect), func(index int) int64 {
			return catalog.TeamSelect[index].Weight
		})
		if err != nil {
			return nil, err
		}
		pool := catalog.TeamSelect[poolIndex].DropID
		candidates := make([]TeamHero, 0, len(catalog.TeamHero))
		for _, hero := range catalog.TeamHero {
			if _, taken := claimed[hero.HeroID]; taken {
				continue
			}
			if hero.DropID == pool {
				candidates = append(candidates, hero)
			}
		}
		if len(candidates) < TeamGroupSize {
			return nil, fmt.Errorf("%w: pool %d has %d heroes", ErrUnavailable, pool, len(candidates))
		}
		for pick := 0; pick < TeamGroupSize; pick++ {
			index, err := pickWeighted(stream, len(candidates), func(index int) int64 { return candidates[index].Weight })
			if err != nil {
				return nil, err
			}
			picked := candidates[index].HeroID
			out = append(out, picked)
			claimed[picked] = struct{}{}
			remaining := candidates[:0]
			for _, candidate := range candidates {
				if candidate.HeroID != picked {
					remaining = append(remaining, candidate)
				}
			}
			candidates = remaining
		}
	}
	return out, nil
}

// rollEvent picks the event row of one node; event id 0 has no row.
func rollEvent(catalog Catalog, eventID int64, stream *cd.Stream) (EventRow, bool, error) {
	if eventID == 0 {
		return EventRow{}, false, nil
	}
	rows := make([]EventRow, 0, 4)
	for _, row := range catalog.Events {
		if row.EventID == eventID {
			rows = append(rows, row)
		}
	}
	if len(rows) == 0 {
		return EventRow{}, false, nil
	}
	if stream == nil {
		return EventRow{}, false, ErrUnavailable
	}
	index, err := pickWeighted(stream, len(rows), func(index int) int64 { return rows[index].Rate })
	if err != nil {
		return EventRow{}, false, err
	}
	return rows[index], true, nil
}

func pickWeighted(stream *cd.Stream, count int, weight func(int) int64) (int, error) {
	if stream == nil || count <= 0 {
		return 0, ErrUnavailable
	}
	total := int64(0)
	for index := 0; index < count; index++ {
		value := weight(index)
		if value <= 0 {
			return 0, errors.New("lvbu catalog weight")
		}
		total += value
	}
	roll := int64(stream.Uniform(uint64(total)))
	seen := int64(0)
	for index := 0; index < count; index++ {
		seen += weight(index)
		if roll < seen {
			return index, nil
		}
	}
	return count - 1, nil
}
