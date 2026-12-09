// Package combatcore is the shared Combat composition core: the embedded
// corpus, entropy key ring and isolated worker that every binary composing
// Combat builds the same way. Mode-specific owners stay with each binary.
package combatcore

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"gxb.local/backend/v2/internal/adapters/combatkeys"
	"gxb.local/backend/v2/internal/adapters/combatworker"
	appcombat "gxb.local/backend/v2/internal/application/combat"
	"gxb.local/backend/v2/internal/content/combatcorpus"
)

// Corpus loads the rules corpus embedded in the binary.
func Corpus() (*combatcorpus.Corpus, error) {
	return combatcorpus.Load()
}

// Keys reads the configured entropy ring. A tool with no production ring may
// pass a fallback version and 32-byte key hex; a deployed binary passes empty
// strings and refuses to start without its real ring.
func Keys(fallbackVersion, fallbackHex string) (appcombat.Keys, error) {
	spec := os.Getenv("GXB_COMBAT_ENTROPY_KEYS")
	if spec == "" && fallbackHex != "" {
		spec = fallbackVersion + "=" + fallbackHex
	}
	current := os.Getenv("GXB_COMBAT_ENTROPY_KEY_CURRENT")
	if current == "" {
		current = fallbackVersion
	}
	if spec == "" || current == "" {
		return nil, fmt.Errorf("combat entropy key ring is not configured")
	}
	return combatkeys.Parse(spec, current)
}

// Binary is the configured worker path, defaulting to gxb-combat-worker next
// to the running executable.
func Binary() (string, error) {
	if configured := os.Getenv("GXB_COMBAT_WORKER_BINARY"); configured != "" {
		return configured, nil
	}
	self, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(self), "gxb-combat-worker"), nil
}

// Limits binds the worker to the deployed corpus so an attempt frozen under
// another corpus can never be reproduced.
func Limits(corpus *combatcorpus.Corpus, binary string) combatworker.Limits {
	return combatworker.Limits{Binary: binary, Deadline: 120 * time.Second, AddressSpace: 4 << 30,
		CPUSeconds: 180, OpenFiles: 64, MaxOutputBytes: 16 << 20, ExpectedCorpus: corpus.ID()}
}

// NewWorker starts the bounded worker launcher and returns its shutdown.
func NewWorker(limits combatworker.Limits, workers int, admissionWait, admissionCap time.Duration) *combatworker.Launcher {
	return combatworker.New(limits, workers, admissionWait, admissionCap)
}
