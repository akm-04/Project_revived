//go:build postgres

package playerdisplay_test

import (
	"os"
	"testing"

	"gxb.local/backend/v2/internal/adapters/combatresolver"
	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/application/events/lvbu"
	"gxb.local/backend/v2/internal/application/events/wavee14b"
	"gxb.local/backend/v2/internal/application/events/zhuge"
	cd "gxb.local/backend/v2/internal/domain/combat"
)

// TestMain registers the event battle rows before the registry freezes, as the
// composition root does (EVENT_BATTLE_BRIDGE_V1 B1), so this package's event
// mode lookups resolve when the compatibility rows left the built-in table.
func TestMain(m *testing.M) {
	modules, err := appevents.NewModules(append(appevents.CoreModules(),
		lvbu.Module(nil, nil, nil, nil),
		wavee14b.Module(nil),
		zhuge.Module(nil, nil, nil),
	)...)
	if err != nil {
		panic(err)
	}
	if err := modules.RegisterBattleModes(); err != nil {
		panic(err)
	}
	if err := cd.FreezeModes(combatresolver.RegisteredTransformIDs()); err != nil {
		panic(err)
	}
	os.Exit(m.Run())
}
