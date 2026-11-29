package builtin

import eventlvbu "gxb.local/backend/v2/internal/foundation/eventlvbu"

// EventLvbuCatalog is the generated event 1083 catalogue. The typed rows and
// their validation live in the shared foundation shape so the content compiler
// and the pure event transitions agree on one definition (I11A_EVENT_LVBU_V1 §1).
type EventLvbuCatalog struct {
	eventlvbu.Catalog
}

// Validate pins the event 1083 catalogue shape.
func (c EventLvbuCatalog) Validate() error { return c.Catalog.Validate() }
