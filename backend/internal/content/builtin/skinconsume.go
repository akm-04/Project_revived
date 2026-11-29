package builtin

import eventskinconsume "gxb.local/backend/v2/internal/foundation/eventskinconsume"

// EventSkinconsumeCatalog is the generated event 1149 skin-consume catalogue.
// The typed rows and their validation live in the shared foundation shape so
// the content compiler and the pure event rules agree on one definition
// (I11A_EVENT_SKINCONSUME_V1 section 3).
type EventSkinconsumeCatalog struct {
	eventskinconsume.Catalog
}

// Validate pins the event 1149 catalogue shape.
func (c EventSkinconsumeCatalog) Validate() error { return c.Catalog.Validate() }
