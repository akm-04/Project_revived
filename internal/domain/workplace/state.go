package workplace

import (
	"sort"

	"gxb.local/backend/v2/internal/domain/grant"
)

type Occurrence struct {
	ID           string
	Team         int64
	Job          int64
	Revision     string
	PolicySHA    string
	Start        int64
	Quote        Quote
	Workers      []Worker
	Fingerprint  string
	Award        map[string]any
	Lines        []grant.Line
	RivalReward  [2]int64
	Attempt      string
	PartnersInfo []map[string]any
}
type State struct {
	Sequence      int64
	Day           int64
	Initialized   bool
	BonusLocation int64
	BonusBase     int64
	BonusUsed     bool
	Slots         map[int64]*Occurrence
	Selections    map[int64][]int64
	Last          map[int64]map[string]any
	Diary         []map[string]any
}

func (s *State) Init() {
	if s.Slots == nil {
		s.Slots = map[int64]*Occurrence{}
	}
	if s.Selections == nil {
		s.Selections = map[int64][]int64{}
	}
	if s.Last == nil {
		s.Last = map[int64]map[string]any{}
	}
	if s.Diary == nil {
		s.Diary = []map[string]any{}
	}
}
func (o Occurrence) Ready(now int64) bool { return now > o.Start+o.Quote.Seconds }
func (s State) Busy(partner int64) bool {
	return s.BusySlot(partner) != 0
}

// BusySlot names the slot holding the partner, or zero when the partner is free.
func (s State) BusySlot(partner int64) int64 {
	for team, o := range s.Slots {
		if o == nil {
			continue
		}
		for _, w := range o.Workers {
			if w.PartnerID == partner {
				return team
			}
		}
	}
	return 0
}

// BusyPartners lists the units currently working in a slot, deduplicated and sorted.
func (s State) BusyPartners() []int64 {
	seen := map[int64]bool{}
	out := []int64{}
	for _, o := range s.Slots {
		if o == nil {
			continue
		}
		for _, w := range o.Workers {
			if seen[w.PartnerID] {
				continue
			}
			seen[w.PartnerID] = true
			out = append(out, w.PartnerID)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}
