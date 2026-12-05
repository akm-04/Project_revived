package campaign

import "gxb.local/backend/v2/internal/domain/modes"

func Cloud(kind int64) bool { return kind >= 40 && kind <= 42 }

// VoyageMission is true for a trial group the stock Voyage (time_travel) window
// lists: source time_travel.lua ids 11..21. Cloud City groups 40..42 are a
// separate window and do not count as a Voyage mission.
func VoyageMission(kind int64) bool { return kind >= 11 && kind <= 21 }

// TrialModifier is the active event modification of one trial scope (Wave E3
// 1078/1079/1080), already stacked by the caller.
type TrialModifier struct {
	AttemptsMultiplier int64
	AllOpen            bool
}

type TrialGroup struct {
	ID         int64   `json:"id"`
	Nodes      []int64 `json:"nodes"`
	DailyLimit int64   `json:"daily_limit"`
	Weekdays   []int64 `json:"weekdays"`
	NextID     int64   `json:"next_id"`
	LastID     int64   `json:"last_id"`
	ConsumeID  int64   `json:"consume_id"`
}

type DailyConsume struct {
	ID    int64 `json:"id"`
	Cost  int64 `json:"cost"`
	Limit int64 `json:"limit"`
	Value int64 `json:"value"`
}

func (c Catalog) Group(kind int64) (TrialGroup, bool) {
	for _, g := range c.TrialGroups {
		if g.ID == kind {
			return g, true
		}
	}
	return TrialGroup{}, false
}

// Prophecy follows the source successor cycle; its epoch anchor is private policy D124.
func (c Catalog) Prophecy(day int64) int64 {
	id := int64(16)
	for n := ((day % 6) + 6) % 6; n > 0; n-- {
		g, ok := c.Group(id)
		if !ok {
			return 0
		}
		id = g.NextID
	}
	return id
}

func (g TrialGroup) Scheduled(c Catalog, day int64) bool {
	if g.NextID != 0 {
		return c.Prophecy(day) == g.ID
	}
	weekday := ((day+3)%7+7)%7 + 1
	for _, w := range g.Weekdays {
		if w == weekday {
			return true
		}
	}
	return false
}

// WithAttempts returns the group as an active attempts multiplier makes it.
// Values <= 1 are no-ops; purchased buys still add on top in TrialRemaining.
// Clamps at math.MaxInt64-1 so g.DailyLimit+buys (buys <= 1) never overflows.
func (g TrialGroup) WithAttempts(multiplier int64) TrialGroup {
	if multiplier > 1 && g.DailyLimit > 0 {
		const maxLimit = (1<<63 - 1) - 1
		if g.DailyLimit > maxLimit/multiplier {
			g.DailyLimit = maxLimit
		} else {
			g.DailyLimit *= multiplier
		}
	}
	return g
}

// Open reports whether the group runs on day, including an event all-open.
func (g TrialGroup) Open(c Catalog, day int64, allOpen bool) bool {
	return allOpen || g.Scheduled(c, day)
}

// TrialRemaining fails closed on a backwards game day instead of resetting future uses.
func (c Catalog) TrialRemaining(p Progress, g TrialGroup, day, buys int64) int64 {
	counter := p.TrialWins[g.ID]
	if counter.Period > day || buys < 0 || buys > 1 {
		return 0
	}
	return max(0, g.DailyLimit+buys-counter.In(day).Used)
}

func (c Catalog) TrialRow(p Progress, g TrialGroup, day, buys int64, functionOpen bool) map[string]any {
	return c.TrialRowWithModifier(p, g, day, buys, functionOpen, TrialModifier{})
}

// TrialRowWithModifier is TrialRow with the active event modifier applied: the
// attempts multiplier raises left_times and max_times, and an all-open scope
// ignores the calendar.
func (c Catalog) TrialRowWithModifier(p Progress, g TrialGroup, day, buys int64, functionOpen bool, modifier TrialModifier) map[string]any {
	effective := g.WithAttempts(modifier.AttemptsMultiplier)
	return map[string]any{"id": g.ID, "left_times": c.TrialRemaining(p, effective, day, buys), "is_open": flag(functionOpen && g.Open(c, day, modifier.AllOpen)), "max_times": effective.DailyLimit + buys, "last_id": g.LastID}
}

func (c Catalog) AdmitTrial(p Progress, kind, id, level, day, buys int64, functionOpen bool) (Node, error) {
	return c.AdmitTrialWithModifier(p, kind, id, level, day, buys, functionOpen, TrialModifier{})
}

// AdmitTrialWithModifier is AdmitTrial with the active event modifier applied.
func (c Catalog) AdmitTrialWithModifier(p Progress, kind, id, level, day, buys int64, functionOpen bool, modifier TrialModifier) (Node, error) {
	g, ok := c.Group(kind)
	if !ok {
		return Node{}, ErrInvalid
	}
	effective := g.WithAttempts(modifier.AttemptsMultiplier)
	n, found := c.Node(id)
	if !found || n.Type != g.ID {
		return Node{}, ErrInvalid
	}
	if !functionOpen || !g.Open(c, day, modifier.AllOpen) || level < n.OpenLevel || id > g.LastID || c.TrialRemaining(p, effective, day, buys) <= 0 {
		return Node{}, ErrRefused
	}
	for i, nid := range g.Nodes {
		if nid != id {
			continue
		}
		if kind >= 40 && i > 0 && p.State(g.Nodes[i-1]).Star == 0 {
			return Node{}, ErrRefused
		}
		return n, nil
	}
	return Node{}, ErrInvalid
}

func (c Catalog) AllowFaction(kind, tableID int64) bool {
	if kind < 11 || kind > 13 {
		return true
	}
	f, ok := c.HeroFactions[tableID]
	return ok && (kind == 11 && f != 3 || kind == 12 && f != 2 || kind == 13 && (f == 2 || f == 3))
}

func (p Progress) withTrialWin(kind, day int64) (Progress, error) {
	return p.withTrialWins(kind, day, 1)
}

func (p Progress) withTrialWins(kind, day, count int64) (Progress, error) {
	if count < 1 {
		return p, ErrRefused
	}
	old := p.TrialWins[kind]
	if old.Period > day {
		return p, ErrRefused
	}
	wins := make(map[int64]modes.Counter, len(p.TrialWins)+1)
	for k, v := range p.TrialWins {
		wins[k] = v
	}
	counter := old.In(day)
	counter.Used += count
	wins[kind] = counter
	p.TrialWins = wins
	return p, nil
}
