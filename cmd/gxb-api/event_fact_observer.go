//go:build postgres

package main

import (
	"gxb.local/backend/v2/internal/adapters/postgres/eventstore"
	"gxb.local/backend/v2/internal/adapters/postgres/i4store"
	appevents "gxb.local/backend/v2/internal/application/events"
)

// newEventFactObserver is the events member of production i5.FactObservers
// (I11A_EVENTS_FACT_BRIDGE_V1 FB3). Both ports are stateless; the transaction
// queryer is supplied by the caller of ObserveTx.
func newEventFactObserver() appevents.FactObserver {
	return appevents.FactObserver{Servers: i4store.PlayerDirectoryReader{}, Store: eventstore.Store{}}
}
