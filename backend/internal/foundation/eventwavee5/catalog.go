// Package eventwavee5 holds the generated Wave E5 exchange-shop catalogue
// shared by the content compiler and the events domain (I11A_EVENTS_WAVE_E5_V1
// section 1). It depends on the standard library only, so the content layer and
// the domain layer read the same typed rows.
package eventwavee5

import (
	"errors"
	"fmt"
)

const (
	ContractID = "I11A_EVENTS_WAVE_E5_V1"
	PolicyID   = "I11A_EVENTS_WAVE_E5_V1"

	SecretShopActivityID       int64 = 1180
	AcademyMarketActivityID    int64 = 1185
	PointExchangeActivityID    int64 = 1018
	ContractExchangeActivityID int64 = 1229

	SecretShopSlots  = 10
	SecretShopNormal = 5
	MarketSlots      = 23

	SecretFreeTicketItemID int64 = 50005221
	MarketCouponItemID     int64 = 50001754
	MarketHeroItemID       int64 = 10001035
)

// PoolItem is one activity_sp_shop_normal/locked row: the item the slot offers,
// its stack count and the stock price the client renders before the discount.
type PoolItem struct {
	ItemID   int64  `json:"item_id"`
	Name     string `json:"name"`
	Num      int64  `json:"num"`
	Type     int64  `json:"type"`
	Price    int64  `json:"price"`
	Discount int64  `json:"discount"`
	Rate     int64  `json:"rate"`
}

// DiscountRow is one activity_sp_shop_discount row. Rates holds the eleven
// per-level appearance weights: index 0..10 is the discount level the slot may
// show (0 is free, 10 is the original price).
type DiscountRow struct {
	ID             int64   `json:"id"`
	Rates          []int64 `json:"rates"`
	IsNotification int64   `json:"is_notification"`
}

// Mission is one activity_sp_shop_mission buy-count threshold and its gift.
type Mission struct {
	ID        int64 `json:"id"`
	Threshold int64 `json:"threshold"`
	GiftID    int64 `json:"gift_id"`
}

// MarketItem is one activity_market_item slot with its personal and server caps
// (-1 is unlimited).
type MarketItem struct {
	ID             int64  `json:"id"`
	ItemID         int64  `json:"item_id"`
	Name           string `json:"name"`
	Num            int64  `json:"num"`
	Price          int64  `json:"price"`
	PersonalLimit  int64  `json:"personal_limit"`
	AllserverLimit int64  `json:"allserver_limit"`
	Hero           bool   `json:"hero,omitempty"`
}

// MarketDiscount is one activity_market_discount basket tier.
type MarketDiscount struct {
	ID    int64 `json:"id"`
	Limit int64 `json:"limit"`
	Num   int64 `json:"num"`
}

// PointRow is one activity_integral exchange row (T0071-A's event, carried here
// only for the shared catalogue census).
type PointRow struct {
	ID       int64 `json:"id"`
	GiftID   int64 `json:"gift_id"`
	Points   int64 `json:"points"`
	Limit    int64 `json:"limit"`
	BeginDay int64 `json:"begin_day"`
}

// PointMission is one activity_mission daily mission row (T0071-A's event).
type PointMission struct {
	ID     int64 `json:"id"`
	Target int64 `json:"target"`
	Points int64 `json:"points"`
}

// ContractRow is one activity_de_exchange row (T0071-A's event).
type ContractRow struct {
	ID        int64 `json:"id"`
	PartnerID int64 `json:"partner_id"`
	Limit     int64 `json:"limit"`
	IsSX      int64 `json:"is_sx"`
	TicketID  int64 `json:"ticket_id"`
	Rate      int64 `json:"rate"`
}

// Activity is one Wave E5 activity's compiled tables.
type Activity struct {
	ActivityID  int64  `json:"activity_id"`
	Kind        string `json:"kind"`
	DefaultDays int64  `json:"default_days"`

	NormalPool   []PoolItem    `json:"normal_pool,omitempty"`
	LockedPool   []PoolItem    `json:"locked_pool,omitempty"`
	Discounts    []DiscountRow `json:"discounts,omitempty"`
	RefreshCosts []int64       `json:"refresh_costs,omitempty"`
	Missions     []Mission     `json:"missions,omitempty"`

	Items           []MarketItem     `json:"items,omitempty"`
	MarketDiscounts []MarketDiscount `json:"market_discounts,omitempty"`

	PointRows     []PointRow     `json:"point_rows,omitempty"`
	PointMissions []PointMission `json:"point_missions,omitempty"`
	ContractRows  []ContractRow  `json:"contract_rows,omitempty"`
}

// Catalog is the generated Wave E5 catalogue.
type Catalog struct {
	SchemaVersion int        `json:"schema_version"`
	ContractID    string     `json:"contract_id"`
	Activities    []Activity `json:"activities"`
}

// Activity returns one compiled activity.
func (c Catalog) Activity(activityID int64) (Activity, bool) {
	for _, activity := range c.Activities {
		if activity.ActivityID == activityID {
			return activity, true
		}
	}
	return Activity{}, false
}

// Validate pins the Wave E5 catalogue census against the stock tables.
func (c Catalog) Validate() error {
	if c.SchemaVersion != 1 || c.ContractID != ContractID || len(c.Activities) != 4 {
		return errors.New("wave e5 catalogue: invalid envelope")
	}
	secret, ok := c.Activity(SecretShopActivityID)
	if !ok {
		return errors.New("wave e5 catalogue: secret shop missing")
	}
	if err := validateSecretShop(secret); err != nil {
		return err
	}
	market, ok := c.Activity(AcademyMarketActivityID)
	if !ok {
		return errors.New("wave e5 catalogue: academy market missing")
	}
	if err := validateMarket(market); err != nil {
		return err
	}
	point, ok := c.Activity(PointExchangeActivityID)
	if !ok || len(point.PointRows) != 7 || len(point.PointMissions) != 5 {
		return errors.New("wave e5 catalogue: point exchange census")
	}
	contract, ok := c.Activity(ContractExchangeActivityID)
	if !ok || len(contract.ContractRows) != 8 {
		return errors.New("wave e5 catalogue: contract exchange census")
	}
	return nil
}

func validateSecretShop(activity Activity) error {
	if activity.Kind != "secret_shop" || activity.DefaultDays != 7 {
		return errors.New("wave e5 catalogue: secret shop shape")
	}
	if len(activity.NormalPool) != 35 || len(activity.LockedPool) != 29 {
		return fmt.Errorf("wave e5 catalogue: secret shop pools %d/%d", len(activity.NormalPool), len(activity.LockedPool))
	}
	if len(activity.Discounts) != 4 || len(activity.Missions) != 6 || len(activity.RefreshCosts) != 330 {
		return errors.New("wave e5 catalogue: secret shop tables")
	}
	for _, row := range activity.Discounts {
		if len(row.Rates) != 11 {
			return errors.New("wave e5 catalogue: secret shop discount vector")
		}
	}
	for _, mission := range activity.Missions {
		if mission.ID <= 0 || mission.Threshold <= 0 || mission.GiftID <= 0 {
			return errors.New("wave e5 catalogue: secret shop mission values")
		}
	}
	for _, item := range activity.NormalPool {
		if item.ItemID <= 0 || item.Num <= 0 || item.Price < 0 || item.Rate < 0 || item.Discount < 0 {
			return errors.New("wave e5 catalogue: secret shop normal row")
		}
	}
	for _, item := range activity.LockedPool {
		if item.ItemID <= 0 || item.Num <= 0 || item.Price < 0 || item.Rate < 0 || item.Discount < 0 {
			return errors.New("wave e5 catalogue: secret shop locked row")
		}
	}
	return nil
}

func validateMarket(activity Activity) error {
	if activity.Kind != "academy_market" || activity.DefaultDays != 7 {
		return errors.New("wave e5 catalogue: academy market shape")
	}
	if len(activity.Items) != MarketSlots || len(activity.MarketDiscounts) != 4 {
		return errors.New("wave e5 catalogue: academy market tables")
	}
	for index, item := range activity.Items {
		if item.ID != int64(index+1) || item.ItemID <= 0 || item.Num <= 0 || item.Price <= 0 {
			return errors.New("wave e5 catalogue: academy market row")
		}
	}
	for index, discount := range activity.MarketDiscounts {
		if discount.ID != int64(index+1) || discount.Limit <= 0 || discount.Num < 0 {
			return errors.New("wave e5 catalogue: academy market discount row")
		}
	}
	return nil
}
