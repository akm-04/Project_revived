package worldboss

import "time"

// CycleDocument is one worldboss.set_cycle request kept as a history revision:
// the server scope and the cycle it applied. Restore re-applies it unchanged.
type CycleDocument struct {
	Server  int64   `json:"server,omitempty"`
	All     bool    `json:"all,omitempty"`
	Mode    string  `json:"mode"`
	BossIDs []int64 `json:"boss_ids,omitempty"`
}

// Validate requires exactly one server scope and a valid mode and boss order.
func (document CycleDocument) Validate() error {
	if document.All && document.Server != 0 || !document.All && document.Server <= 0 {
		return ErrInvalid
	}
	return ValidateOperatorCycle(document.Mode, document.BossIDs)
}

// ValidateOperatorCycle is the shared gate of the operator cycle writers.
func ValidateOperatorCycle(mode string, bossIDs []int64) error {
	switch mode {
	case CycleDefault:
		if len(bossIDs) != 0 {
			return ErrInvalid
		}
	case CycleCurrentBoss:
		if len(bossIDs) != 1 || !ValidCycle(bossIDs) {
			return ErrInvalid
		}
	case FixedCycleMode:
		if !ValidCycle(bossIDs) {
			return ErrInvalid
		}
	default:
		return ErrInvalid
	}
	return nil
}

// CycleRevision is one append-only worldboss cycle document.
type CycleRevision struct {
	Revision     int64         `json:"revision"`
	Document     CycleDocument `json:"document"`
	Digest       string        `json:"digest"`
	CommandKey   string        `json:"command_key"`
	Command      string        `json:"command"`
	RestoredFrom int64         `json:"restored_from,omitempty"`
	AppliedAt    time.Time     `json:"applied_at"`
}
