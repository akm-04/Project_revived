package lvbu

import (
	"errors"
	"fmt"
)

// State is one player's event 1083 progress payload (I11A_EVENT_LVBU_V1 §2).
// ResetDay and the ladder score live beside the payload in their own columns.
type State struct {
	ResetDay        int64   `json:"-"`
	CampaignID      int64   `json:"campaign_id"`
	EventID         int64   `json:"event_id"`
	Status          int64   `json:"status"`
	Walk            int64   `json:"walk"`
	DailyEnter      int64   `json:"daily_enter"`
	FreeChangeTimes int64   `json:"free_change_times"`
	LuckyStar       int64   `json:"lucky_star"`
	Luck            int64   `json:"luck"`
	Normal          int64   `json:"normal"`
	Super           int64   `json:"super"`
	SummonTimes     int64   `json:"summon_times"`
	FreeSummonTimes int64   `json:"free_summon_times"`
	IsAwards        []int64 `json:"is_awards"`
	ExchangeTimes   []int64 `json:"exchange_times"`
	FengxianTimes   int64   `json:"fengxian_times"`
	LvbuSPTimes     int64   `json:"lvbusp_times"`
	CardClaimed     bool    `json:"card_claimed"`
	PartnerIDs      []int64 `json:"partner_ids"`
	RandomIDs       []int64 `json:"random_ids"`
	CurSelect       []int64 `json:"cur_select"`
}

// Initial is the never-played state of one occurrence day.
func Initial(catalog Catalog, day int64) (State, error) {
	team, err := catalog.StartTeam()
	if err != nil {
		return State{}, err
	}
	if len(team) != TeamSize {
		return State{}, fmt.Errorf("%w: start team has %d heroes", ErrUnavailable, len(team))
	}
	return State{
		ResetDay:        day,
		CampaignID:      0,
		EventID:         0,
		Status:          0,
		Walk:            DailyWalk,
		DailyEnter:      0,
		FreeChangeTimes: DailyFreeChanges,
		LuckyStar:       0,
		Luck:            0,
		Normal:          0,
		Super:           0,
		SummonTimes:     0,
		FreeSummonTimes: DailyFreeSummons,
		IsAwards:        make([]int64, AwardSlots),
		ExchangeTimes:   make([]int64, ExchangeRows),
		FengxianTimes:   0,
		LvbuSPTimes:     0,
		PartnerIDs:      team,
		RandomIDs:       nil,
		CurSelect:       nil,
	}, nil
}

// ResetDaily applies the lazy 05:00 reset: a new game day restores the daily
// walk and free changes/draws and clears the daily entry mark. Progress,
// campaign position, lucky stars and counters persist.
func ResetDaily(state State, day int64) State {
	if state.ResetDay == day {
		return state
	}
	out := Clone(state)
	out.ResetDay = day
	out.Walk = DailyWalk
	out.FreeChangeTimes = DailyFreeChanges
	out.FreeSummonTimes = DailyFreeSummons
	out.DailyEnter = 0
	return out
}

// Clone deep-copies the slices a transition may append to.
func Clone(state State) State {
	out := state
	out.IsAwards = append([]int64(nil), state.IsAwards...)
	out.ExchangeTimes = append([]int64(nil), state.ExchangeTimes...)
	out.PartnerIDs = append([]int64(nil), state.PartnerIDs...)
	out.RandomIDs = append([]int64(nil), state.RandomIDs...)
	out.CurSelect = append([]int64(nil), state.CurSelect...)
	return out
}

// Validate checks every counter and array the payload reader indexes.
func (state State) Validate() error {
	if state.ResetDay < 0 {
		return errors.New("lvbu state reset day")
	}
	if state.CampaignID < -1 || state.CampaignID >= CampaignNodes {
		return fmt.Errorf("lvbu state campaign %d", state.CampaignID)
	}
	if state.EventID < 0 || state.Status < 0 {
		return errors.New("lvbu state event/status")
	}
	if state.Walk < 0 || state.Walk > DailyWalk {
		return fmt.Errorf("lvbu state walk %d", state.Walk)
	}
	if state.DailyEnter < 0 || state.DailyEnter > 1 || state.FreeChangeTimes < 0 || state.LuckyStar < 0 || state.Luck < 0 || state.Normal < 0 || state.Super < 0 || state.SummonTimes < 0 || state.FreeSummonTimes < 0 || state.FengxianTimes < 0 || state.LvbuSPTimes < 0 {
		return errors.New("lvbu state negative counter")
	}
	if len(state.IsAwards) != AwardSlots || len(state.ExchangeTimes) != ExchangeRows || len(state.PartnerIDs) != TeamSize || len(state.RandomIDs) > RandomTeamSize || len(state.CurSelect) > TeamSize {
		return errors.New("lvbu state array length")
	}
	for _, award := range state.IsAwards {
		if award != 0 && award != 1 {
			return errors.New("lvbu state award flag")
		}
	}
	for _, used := range state.ExchangeTimes {
		if used < 0 {
			return errors.New("lvbu state exchange counter")
		}
	}
	return nil
}
