package skinshop

import (
	"context"
	"time"

	"gxb.local/backend/v2/internal/application/operator"
	d "gxb.local/backend/v2/internal/domain/skinshop"
	"gxb.local/backend/v2/internal/foundation/policy"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// TuningCatalogBase is one row's stock price in each compiled currency.
type TuningCatalogBase struct {
	Crystal  int64 `json:"crystal"`
	Fragment int64 `json:"fragment"`
	Coin     int64 `json:"coin"`
}

// TuningCatalogEffective is the price the shop charges now for the row's
// offered currency after the overlay's product, discount and price rules.
type TuningCatalogEffective struct {
	Currency int64 `json:"currency"`
	Price    int64 `json:"price"`
	Discount int64 `json:"discount"`
}

// TuningCatalogRow is one avartar_mall row as the GUI table shows it.
type TuningCatalogRow struct {
	ID         int64                  `json:"id"`
	ItemID     int64                  `json:"item_id"`
	ModelID    int64                  `json:"model_id"`
	HeroID     int64                  `json:"hero_id"`
	Stock      bool                   `json:"stock"`
	Base       TuningCatalogBase      `json:"base"`
	VisibleNow bool                   `json:"visible_now"`
	Effective  TuningCatalogEffective `json:"effective"`
}

// TuningCatalogResult is the tuning.skinshop.catalog reply. The window is zero
// outside auto_rotate, like the MID 2980 reply.
type TuningCatalogResult struct {
	WindowStart int64              `json:"window_start"`
	WindowEnd   int64              `json:"window_end"`
	Rows        []TuningCatalogRow `json:"rows"`
}

// Catalog answers every compiled row against the overlay in force at one read
// instant. It runs one read-only transaction and writes nothing.
func (service TuningReadService) Catalog(ctx context.Context) (TuningCatalogResult, error) {
	if service.Store == nil || service.Runner.DB == nil {
		return TuningCatalogResult{}, operator.ErrUnavailable
	}
	current, err := service.Operations.New(policy.Set{})
	if err != nil {
		return TuningCatalogResult{}, err
	}
	var stored TuningRevision
	found := false
	_, err = service.Runner.Run(ctx, current, tuningProfile(), tx.Options{Isolation: tx.RepeatableRead, ReadOnly: true}, tx.RetryPolicy{MaxAttempts: 1}, nil, func(ctx context.Context, scope tx.Scope) error {
		row, readFound, readErr := service.Store.TuningCurrentTx(ctx, scope.Tx, false)
		if readErr != nil {
			return readErr
		}
		stored, found = row, readFound
		return nil
	})
	if err != nil {
		return TuningCatalogResult{}, err
	}
	overlay := d.FactoryOverlay()
	if found && stored.Document.Validate(d.DefaultCatalog()) == nil {
		overlay = stored.Document
	}
	return tuningCatalogReply(current.StartedAt, overlay), nil
}

// tuningCatalogReply resolves the compiled catalogue against one overlay. It
// prices every row through the domain's EffectivePrice so the reply can never
// disagree with MID 2981.
func tuningCatalogReply(now time.Time, overlay d.Overlay) TuningCatalogResult {
	catalog := d.DefaultCatalog()
	view := d.Resolve(now, overlay, catalog)
	visible := make(map[int64]struct{}, len(view.VisibleIDs))
	for _, id := range view.VisibleIDs {
		visible[id] = struct{}{}
	}
	result := TuningCatalogResult{Rows: make([]TuningCatalogRow, 0, catalog.Len())}
	if !view.WindowStart.IsZero() {
		result.WindowStart = view.WindowStart.Unix()
		result.WindowEnd = view.WindowEnd.Unix()
	}
	for _, id := range catalog.IDs() {
		row, _ := catalog.Row(id)
		currency := row.PrimaryCurrency()
		if override, ok := overlay.Currency[id]; ok {
			currency = override
		}
		discount := overlay.GlobalDiscount
		if override, ok := overlay.Discount[id]; ok {
			discount = override
		}
		effective := TuningCatalogEffective{Currency: currency, Discount: discount}
		if price, err := d.EffectivePrice(row, overlay, currency); err == nil {
			effective.Price = price
		}
		_, visibleNow := visible[id]
		result.Rows = append(result.Rows, TuningCatalogRow{
			ID:         row.ID,
			ItemID:     row.ItemID,
			ModelID:    row.ModelID,
			HeroID:     row.HeroID,
			Stock:      id <= d.StockRowCount,
			Base:       TuningCatalogBase{Crystal: row.Crystal, Fragment: row.Fragment, Coin: row.Coin},
			VisibleNow: visibleNow,
			Effective:  effective,
		})
	}
	return result
}
