package builtin

import eventzhuge "gxb.local/backend/v2/internal/foundation/eventzhuge"

// EventZhugeCatalog is the generated event 1109 catalogue. The typed rows and
// their validation live in the shared foundation shape so the content compiler
// and the pure event transitions agree on one definition (I11A_EVENT_ZHUGE_V1 §1).
type EventZhugeCatalog struct {
	eventzhuge.Catalog
}

// Validate pins the event 1109 catalogue shape.
func (c EventZhugeCatalog) Validate() error { return c.Catalog.Validate() }
