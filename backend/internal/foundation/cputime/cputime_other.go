//go:build !linux

package cputime

import "time"

// Total reports zero where the platform exposes no process CPU clock. The bench
// status prints the server CPU column as zero there; the wall time and the
// engine comparison stay valid.
// shortcut: Linux-only CPU accounting, add a platform reader if the backend
// ever runs the harness elsewhere.
func Total() time.Duration { return 0 }
