package skinshop

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"sort"
	"time"
)

// View is the resolved overlay at one instant: the visible rows, the effective
// per-row overrides and, for auto_rotate, the rotation window.
type View struct {
	Mode           string
	VisibleIDs     []int64
	Pinned         []int64
	Disabled       []int64
	GlobalDiscount int64
	Discount       map[int64]int64
	Price          map[int64]int64
	Currency       map[int64]int64
	Rotation       Rotation
	WindowStart    time.Time
	WindowEnd      time.Time
}

// Resolve computes the visible catalogue and the effective overrides for one
// instant. Rotation depends only on nowUTC, the period and the seed, so every
// server agrees and the selection changes only at a window boundary.
func Resolve(now time.Time, overlay Overlay, catalog Catalog) View {
	disabled := make(map[int64]struct{}, len(overlay.Disabled))
	for _, id := range overlay.Disabled {
		disabled[id] = struct{}{}
	}
	visible := map[int64]struct{}{}
	add := func(id int64) {
		if _, hidden := disabled[id]; hidden {
			return
		}
		visible[id] = struct{}{}
	}
	switch overlay.Mode {
	case ModeStockOnly:
		for id := int64(1); id <= StockRowCount; id++ {
			add(id)
		}
	case ModeAllSkins:
		for _, id := range catalog.IDs() {
			add(id)
		}
	case ModeManual:
		if len(overlay.Pinned) == 0 {
			for _, id := range catalog.IDs() {
				add(id)
			}
			break
		}
		for _, id := range overlay.Pinned {
			add(id)
		}
	case ModeAutoRotate:
		for _, id := range overlay.Pinned {
			add(id)
		}
		for _, id := range rotateWindow(now, overlay.Rotation, overlay.Disabled, catalog) {
			add(id)
		}
	default:
		for id := int64(1); id <= StockRowCount; id++ {
			add(id)
		}
	}
	ids := make([]int64, 0, len(visible))
	for id := range visible {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(left, right int) bool { return ids[left] < ids[right] })

	view := View{
		Mode:           overlay.Mode,
		VisibleIDs:     ids,
		Pinned:         append([]int64(nil), overlay.Pinned...),
		Disabled:       append([]int64(nil), overlay.Disabled...),
		GlobalDiscount: overlay.GlobalDiscount,
		Discount:       map[int64]int64{},
		Price:          map[int64]int64{},
		Currency:       map[int64]int64{},
		Rotation:       overlay.Rotation,
	}
	visibleSet := make(map[int64]struct{}, len(ids))
	for _, id := range ids {
		visibleSet[id] = struct{}{}
		percent := overlay.GlobalDiscount
		if override, ok := overlay.Discount[id]; ok {
			percent = override
		}
		if percent > 0 {
			view.Discount[id] = percent
		}
	}
	for id, price := range overlay.Price {
		if _, ok := visibleSet[id]; ok {
			view.Price[id] = price
		}
	}
	for id, subType := range overlay.Currency {
		if _, ok := visibleSet[id]; ok {
			view.Currency[id] = subType
		}
	}
	if overlay.Mode == ModeAutoRotate && overlay.Rotation.PeriodHours > 0 {
		view.WindowStart, view.WindowEnd = rotationWindow(now, overlay.Rotation.PeriodHours)
	}
	return view
}

func rotationWindow(now time.Time, periodHours int64) (time.Time, time.Time) {
	period := periodHours * 3600
	if period <= 0 {
		return time.Time{}, time.Time{}
	}
	seconds := now.UTC().Unix()
	start := seconds - seconds%period
	return time.Unix(start, 0).UTC(), time.Unix(start+period, 0).UTC()
}

// rotateWindow returns the deterministic selection of one window. Candidates
// are every row except the disabled set; pinned rows are added by the caller.
func rotateWindow(now time.Time, rotation Rotation, disabled []int64, catalog Catalog) []int64 {
	if rotation.PeriodHours <= 0 || rotation.Count <= 0 {
		return nil
	}
	start, _ := rotationWindow(now, rotation.PeriodHours)
	hidden := make(map[int64]struct{}, len(disabled))
	for _, id := range disabled {
		hidden[id] = struct{}{}
	}
	windowIndex := start.Unix() / (rotation.PeriodHours * 3600)
	type scored struct {
		score [32]byte
		id    int64
	}
	candidates := make([]scored, 0, catalog.Len())
	for _, id := range catalog.IDs() {
		if _, skip := hidden[id]; skip {
			continue
		}
		candidates = append(candidates, scored{score: rotationScore(rotation.Seed, windowIndex, id), id: id})
	}
	sort.Slice(candidates, func(left, right int) bool {
		comparison := bytes.Compare(candidates[left].score[:], candidates[right].score[:])
		if comparison != 0 {
			return comparison < 0
		}
		return candidates[left].id < candidates[right].id
	})
	count := int(rotation.Count)
	if count > len(candidates) {
		count = len(candidates)
	}
	out := make([]int64, 0, count)
	for _, candidate := range candidates[:count] {
		out = append(out, candidate.id)
	}
	return out
}

func rotationScore(seed, windowIndex, id int64) [32]byte {
	var raw [24]byte
	binary.BigEndian.PutUint64(raw[0:8], uint64(seed))
	binary.BigEndian.PutUint64(raw[8:16], uint64(windowIndex))
	binary.BigEndian.PutUint64(raw[16:24], uint64(id))
	return sha256.Sum256(raw[:])
}

// String renders the window for diagnostics.
func (v View) String() string {
	return fmt.Sprintf("skinshop mode=%s visible=%d window=%s..%s", v.Mode, len(v.VisibleIDs), v.WindowStart.Format(time.RFC3339), v.WindowEnd.Format(time.RFC3339))
}
