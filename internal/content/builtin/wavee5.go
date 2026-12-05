package builtin

import "gxb.local/backend/v2/internal/foundation/eventwavee5"

// EventWaveE5Catalog is the generated Wave E5 exchange-shop catalogue
// (I11A_EVENTS_WAVE_E5_V1 section 1.2). The typed rows and their qualification
// live in internal/foundation/eventwavee5 so the content layer and the events
// domain read one definition.
type EventWaveE5Catalog = eventwavee5.Catalog

// EventWaveE5Activity is one compiled Wave E5 activity.
type EventWaveE5Activity = eventwavee5.Activity

// EventWaveE5PoolItem is one Secret Shop pool row.
type EventWaveE5PoolItem = eventwavee5.PoolItem

// EventWaveE5Discount is one Secret Shop discount vector.
type EventWaveE5Discount = eventwavee5.DiscountRow

// EventWaveE5Mission is one Secret Shop buy-count mission.
type EventWaveE5Mission = eventwavee5.Mission

// EventWaveE5MarketItem is one Academy Supermarket slot.
type EventWaveE5MarketItem = eventwavee5.MarketItem

// EventWaveE5MarketDiscount is one Academy Supermarket basket tier.
type EventWaveE5MarketDiscount = eventwavee5.MarketDiscount

// EventWaveE5PointRow is one Point Exchange offer.
type EventWaveE5PointRow = eventwavee5.PointRow

// EventWaveE5PointMission is one Point Exchange daily mission.
type EventWaveE5PointMission = eventwavee5.PointMission

// EventWaveE5ContractRow is one Contract Exchange row.
type EventWaveE5ContractRow = eventwavee5.ContractRow
