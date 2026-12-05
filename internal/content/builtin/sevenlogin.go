package builtin

import eventsevenlogin "gxb.local/backend/v2/internal/foundation/eventsevenlogin"

// EventSevenLoginCatalog is the generated event 1003 seven-day login
// catalogue. Its typed rows and validation live in the shared foundation shape
// so the content compiler and the content store agree on one definition
// (I11A_EVENT_SEVENLOGIN_V1).
type EventSevenLoginCatalog struct {
	eventsevenlogin.Catalog
}

// Validate pins the seven-day login catalogue shape.
func (c EventSevenLoginCatalog) Validate() error { return c.Catalog.Validate() }
