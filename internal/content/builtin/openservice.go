package builtin

import eventopenservice "gxb.local/backend/v2/internal/foundation/eventopenservice"

// EventOpenServiceCatalog is the generated event 1042 Launch Carnival
// catalogue. Its typed rows and validation live in the shared foundation shape
// so the content compiler and the content store agree on one definition
// (I11A_EVENTS_WAVE_E1_V1 section 2.4).
type EventOpenServiceCatalog struct {
	eventopenservice.Catalog
}

// Validate pins the event 1042 catalogue shape.
func (c EventOpenServiceCatalog) Validate() error { return c.Catalog.Validate() }
