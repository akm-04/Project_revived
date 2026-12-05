package builtin

import eventsolarwheel "gxb.local/backend/v2/internal/foundation/eventsolarwheel"

// EventSolarwheelCatalog is the generated event 1100 Lucky Wheel-Solar
// catalogue. The typed rows and their validation live in the shared foundation
// shape so the content compiler and the pure event rules agree on one
// definition (I11A_EVENTS_X33_FAMILIES_V1 section 5).
type EventSolarwheelCatalog struct {
	eventsolarwheel.Catalog
}

// Validate pins the event 1100 catalogue shape.
func (c EventSolarwheelCatalog) Validate() error { return c.Catalog.Validate() }
