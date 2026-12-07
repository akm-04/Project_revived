package skinshop

import "errors"

const (
	// PolicyID is the receipt policy version of the skin-shop purchase.
	PolicyID = "I11A_SKINSHOP_V1"
	// ReceiptClass is the operation class of the purchase receipt.
	ReceiptClass = "I11A_SKINSHOP"

	// ModeStockOnly is the factory mode: only the 32 rows shipped in the stock
	// avartar_mall.lua are visible.
	ModeStockOnly = "stock_only"
	// ModeAllSkins exposes every compiled skin row.
	ModeAllSkins = "all_skins"
	// ModeManual exposes the pinned set (or every row minus disabled when no
	// row is pinned).
	ModeManual = "manual"
	// ModeAutoRotate exposes pinned rows plus a deterministic window selection.
	ModeAutoRotate = "auto_rotate"

	// CurrencyCrystal is sub_type 2 (crystal wallet).
	CurrencyCrystal int64 = 2
	// CurrencySkinCoin is sub_type 3 (skin_coin scalar).
	CurrencySkinCoin int64 = 3
	// CurrencyOldCoin is sub_type 9 (item 50001180).
	CurrencyOldCoin int64 = 9
	// CurrencySkinFragment is sub_type 10 (skin_fragment scalar).
	CurrencySkinFragment int64 = 10

	// SkinTicketItemID is misc.skinTicketId, the sub_type 9 currency item.
	SkinTicketItemID int64 = 50001180

	// StockRowCount is the number of rows the stock table ships.
	StockRowCount int64 = 32
	// MaxDiscount is the largest accepted percent-off value.
	MaxDiscount int64 = 90
)

var (
	ErrInvalid        = errors.New("skinshop: invalid request")
	ErrRefused        = errors.New("skinshop: refused")
	ErrAlreadyOwned   = errors.New("skinshop: skin already owned")
	ErrUnavailable    = errors.New("skinshop: unavailable")
	ErrOverlayInvalid = errors.New("skinshop: invalid operator overlay")
)

// Row is one compiled avartar_mall row.
type Row struct {
	ID       int64
	ItemID   int64
	ModelID  int64
	HeroID   int64
	SaleType int64
	Crystal  int64
	Fragment int64
	Coin     int64
}

// BasePrice returns the stock price of one currency sub_type. Rows 1..16 are
// crystal-priced; rows 17..262 offer skin_fragment and skin_coin.
func (r Row) BasePrice(subType int64) (int64, bool) {
	switch subType {
	case CurrencyCrystal:
		return r.Crystal, r.Crystal > 0
	case CurrencySkinCoin:
		return r.Coin, r.Coin > 0
	case CurrencySkinFragment:
		return r.Fragment, r.Fragment > 0
	}
	return 0, false
}

// PrimaryCurrency is the currency the row's price override names when the
// operator does not force one: crystal for a crystal row, otherwise
// skin_fragment (the first part of a stock "fragment|coin" price).
func (r Row) PrimaryCurrency() int64 {
	if r.Crystal > 0 {
		return CurrencyCrystal
	}
	if r.Fragment > 0 {
		return CurrencySkinFragment
	}
	return CurrencySkinCoin
}

// SubTypes returns the stock currencies of the row in ascending order.
func (r Row) SubTypes() []int64 {
	out := make([]int64, 0, 2)
	if r.Crystal > 0 {
		out = append(out, CurrencyCrystal)
	}
	if r.Coin > 0 {
		out = append(out, CurrencySkinCoin)
	}
	if r.Fragment > 0 {
		out = append(out, CurrencySkinFragment)
	}
	return out
}

// Catalog is the immutable compiled skin catalogue.
type Catalog struct {
	rows  map[int64]Row
	order []int64
}

// DefaultCatalog returns the compiled stock catalogue.
func DefaultCatalog() Catalog {
	catalog := Catalog{rows: make(map[int64]Row, len(Rows)), order: make([]int64, 0, len(Rows))}
	for _, row := range Rows {
		catalog.rows[row.ID] = row
		catalog.order = append(catalog.order, row.ID)
	}
	return catalog
}

// Row returns one row by avartar_mall id.
func (c Catalog) Row(id int64) (Row, bool) {
	row, ok := c.rows[id]
	return row, ok
}

// IDs returns every row id in ascending order.
func (c Catalog) IDs() []int64 {
	return append([]int64(nil), c.order...)
}

// Len returns the compiled row count.
func (c Catalog) Len() int { return len(c.order) }

// DiscountedPrice applies an integer percent-off to a base price.
func DiscountedPrice(base, percent int64) int64 {
	if percent <= 0 {
		return base
	}
	return base * (100 - percent) / 100
}

// EffectivePrice returns the server-authoritative price of one currency
// sub_type after the overlay's currency, price and discount rules.
func EffectivePrice(row Row, overlay Overlay, subType int64) (int64, error) {
	primary := row.PrimaryCurrency()
	if override, ok := overlay.Currency[row.ID]; ok {
		if subType != override {
			return 0, ErrRefused
		}
		primary = override
	}
	base, ok := row.BasePrice(subType)
	if subType == primary {
		if override, priced := overlay.Price[row.ID]; priced {
			base, ok = override, true
		}
	}
	if !ok || base <= 0 {
		return 0, ErrRefused
	}
	percent := overlay.GlobalDiscount
	if override, ok := overlay.Discount[row.ID]; ok {
		percent = override
	}
	price := DiscountedPrice(base, percent)
	if price <= 0 {
		return 0, ErrRefused
	}
	return price, nil
}
