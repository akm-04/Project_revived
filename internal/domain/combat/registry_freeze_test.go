package combat

import (
	"os"
	"testing"
)

// TestMain freezes the built-in registry before any test looks a mode up. The
// transform set is the one the compiled rows name, so the domain package needs
// no adapter import (production passes the resolver's set).
func TestMain(m *testing.M) {
	transforms := make(map[string]bool)
	for _, registration := range modeRegistrations {
		if registration.Transform != "" {
			transforms[registration.Transform] = true
		}
	}
	if err := FreezeModes(transforms); err != nil {
		panic(err)
	}
	os.Exit(m.Run())
}
