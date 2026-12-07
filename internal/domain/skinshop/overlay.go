package skinshop

// Rotation is the deterministic auto-rotation policy of the overlay.
type Rotation struct {
	PeriodHours int64 `json:"period_hours"`
	Seed        int64 `json:"seed"`
	Count       int64 `json:"count"`
}

// Overlay is the validated operator document stored in operator_tuning_history
// under the skinshop overlay.
type Overlay struct {
	Revision       int64           `json:"revision"`
	Mode           string          `json:"mode"`
	Pinned         []int64         `json:"pinned"`
	Disabled       []int64         `json:"disabled"`
	GlobalDiscount int64           `json:"global_discount"`
	Discount       map[int64]int64 `json:"discount"`
	Price          map[int64]int64 `json:"price"`
	Currency       map[int64]int64 `json:"currency"`
	Rotation       Rotation        `json:"rotation"`
}

// FactoryOverlay is the revision-1 document: the stock 32 rows, no overrides.
func FactoryOverlay() Overlay {
	return Overlay{
		Revision: 1,
		Mode:     ModeStockOnly,
		Pinned:   []int64{},
		Disabled: []int64{},
		Discount: map[int64]int64{},
		Price:    map[int64]int64{},
		Currency: map[int64]int64{},
		Rotation: Rotation{PeriodHours: 24, Seed: 0, Count: 0},
	}
}

const (
	maxRotationPeriodHours int64 = 8760
	maxPrice               int64 = 1 << 40
)

func validMode(mode string) bool {
	switch mode {
	case ModeStockOnly, ModeAllSkins, ModeManual, ModeAutoRotate:
		return true
	}
	return false
}

// validCurrency is the set an operator may force on a row. Only crystal and
// skin_coin have a single-button stock sale type, so a forced old skin ticket
// or fragment row cannot be shown without a companion price; those two stay
// stock-priced. A stock fragment|coin row keeps its two buttons.
func validCurrency(subType int64) bool {
	switch subType {
	case CurrencyCrystal, CurrencySkinCoin:
		return true
	}
	return false
}

// Validate rejects an overlay naming an unknown row, an out-of-range value or
// an inconsistent rotation before it can replace the document in force.
func (overlay Overlay) Validate(catalog Catalog) error {
	if overlay.Revision < 0 || !validMode(overlay.Mode) {
		return ErrOverlayInvalid
	}
	if overlay.GlobalDiscount < 0 || overlay.GlobalDiscount > MaxDiscount {
		return ErrOverlayInvalid
	}
	disabled := make(map[int64]struct{}, len(overlay.Disabled))
	for _, id := range overlay.Disabled {
		if _, ok := catalog.Row(id); !ok {
			return ErrOverlayInvalid
		}
		if _, duplicate := disabled[id]; duplicate {
			return ErrOverlayInvalid
		}
		disabled[id] = struct{}{}
	}
	pinned := make(map[int64]struct{}, len(overlay.Pinned))
	for _, id := range overlay.Pinned {
		if _, ok := catalog.Row(id); !ok {
			return ErrOverlayInvalid
		}
		if _, duplicate := pinned[id]; duplicate {
			return ErrOverlayInvalid
		}
		pinned[id] = struct{}{}
	}
	for id := range pinned {
		if _, conflict := disabled[id]; conflict {
			return ErrOverlayInvalid
		}
	}
	for id, percent := range overlay.Discount {
		if _, ok := catalog.Row(id); !ok || percent < 0 || percent > MaxDiscount {
			return ErrOverlayInvalid
		}
	}
	for id, price := range overlay.Price {
		if _, ok := catalog.Row(id); !ok || price <= 0 || price > maxPrice {
			return ErrOverlayInvalid
		}
	}
	for id, subType := range overlay.Currency {
		row, ok := catalog.Row(id)
		if !ok || !validCurrency(subType) {
			return ErrOverlayInvalid
		}
		if _, priced := overlay.Price[id]; !priced {
			if _, supported := row.BasePrice(subType); !supported {
				return ErrOverlayInvalid
			}
		}
	}
	rotation := overlay.Rotation
	if rotation.Seed < 0 || rotation.Count < 0 || rotation.Count > int64(catalog.Len()) {
		return ErrOverlayInvalid
	}
	if overlay.Mode == ModeAutoRotate {
		if rotation.PeriodHours < 1 || rotation.PeriodHours > maxRotationPeriodHours || rotation.Count < 1 {
			return ErrOverlayInvalid
		}
		return nil
	}
	if rotation.PeriodHours != 0 && (rotation.PeriodHours < 1 || rotation.PeriodHours > maxRotationPeriodHours) {
		return ErrOverlayInvalid
	}
	return nil
}
