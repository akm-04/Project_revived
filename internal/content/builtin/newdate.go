package builtin

import eventnewdate "gxb.local/backend/v2/internal/foundation/eventnewdate"

// EventNewDateCatalog is the generated partner-dating seven-day login
// catalogue of events 1107 and 1126 (I11A_EVENTS_WAVE_E1_V1 section 2.3).
type EventNewDateCatalog struct {
	eventnewdate.Catalog
}

// Validate pins the dating catalogue shape.
func (c EventNewDateCatalog) Validate() error { return c.Catalog.Validate() }
