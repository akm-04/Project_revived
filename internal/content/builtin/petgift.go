package builtin

import eventpetgift "gxb.local/backend/v2/internal/foundation/eventpetgift"

// EventPetgiftCatalog is the generated event 1057 pet-gift catalogue. Its
// typed rows and validation live in the shared foundation shape so the content
// compiler and the pure event rules agree on one definition
// (I11A_EVENTS_X33_FAMILIES_V1 section 4).
type EventPetgiftCatalog struct {
	eventpetgift.Catalog
}

// Validate pins the event 1057 catalogue shape.
func (c EventPetgiftCatalog) Validate() error { return c.Catalog.Validate() }
