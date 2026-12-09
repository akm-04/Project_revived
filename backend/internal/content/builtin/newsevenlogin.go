package builtin

import eventnewsevenlogin "gxb.local/backend/v2/internal/foundation/eventnewsevenlogin"

// EventNewSevenLoginCatalog is the generated event 1200 account seven-day
// login catalogue (I11A_EVENTS_WAVE_E1_V1 section 2.3).
type EventNewSevenLoginCatalog struct {
	eventnewsevenlogin.Catalog
}

// Validate pins the seven-day login catalogue shape.
func (c EventNewSevenLoginCatalog) Validate() error { return c.Catalog.Validate() }
