package builtin

import eventrecharge "gxb.local/backend/v2/internal/foundation/eventrecharge"

// EventRechargeCatalog is the generated event 1102/1103 recharge-board
// catalogue. The typed rows and their validation live in the shared foundation
// shape so the content compiler and the pure event rules agree on one
// definition (I11A_EVENT_RECHARGE_V1 section 2).
type EventRechargeCatalog struct {
	eventrecharge.Catalog
}

// Validate pins the recharge-board catalogue shape.
func (c EventRechargeCatalog) Validate() error { return c.Catalog.Validate() }
