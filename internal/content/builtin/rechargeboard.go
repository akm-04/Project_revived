package builtin

import eventrechargeboard "gxb.local/backend/v2/internal/foundation/eventrechargeboard"

// EventRechargeboardCatalog is the generated event 1058/1072/1073 board
// catalogue. Its typed rows and validation live in the shared foundation shape
// so the content compiler and the content store agree on one definition
// (I11A_RECHARGEBOARD_CONTENT_V1 B1).
type EventRechargeboardCatalog struct {
	eventrechargeboard.Catalog
}

// Validate pins the rechargeboard catalogue shape.
func (c EventRechargeboardCatalog) Validate() error { return c.Catalog.Validate() }
