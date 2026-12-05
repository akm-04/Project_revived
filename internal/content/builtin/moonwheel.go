package builtin

import eventmoonwheel "gxb.local/backend/v2/internal/foundation/eventmoonwheel"

// EventMoonwheelCatalog is the generated event 1090 Lucky Wheel-Moon
// catalogue. The typed rows and their validation live in the shared foundation
// shape so the content compiler and the pure event rules agree on one
// definition (I11A_EVENTS_WAVE_E6_V1 section 1.1).
type EventMoonwheelCatalog struct {
	eventmoonwheel.Catalog
}

// Validate pins the event 1090 catalogue shape.
func (c EventMoonwheelCatalog) Validate() error { return c.Catalog.Validate() }
