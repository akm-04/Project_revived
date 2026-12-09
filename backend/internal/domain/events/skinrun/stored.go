package skinrun

import "time"

// Stored is one immutable staged run as the store returns it. DefinitionBytes
// are exactly the bytes the run sha256 covers.
type Stored struct {
	RunID           int64
	Template        string
	ActivityID      int64
	Name            string
	Definition      Definition
	DefinitionBytes []byte
	SHA256          string
	CreatedAt       time.Time
	StagedBy        string
}

// Stamp is the run identity a release or an occurrence carries.
type Stamp struct {
	RunID  int64  `json:"run_id"`
	SHA256 string `json:"sha256"`
}

// StampOf returns the run's release/occurrence identity.
func (stored Stored) Stamp() Stamp {
	return Stamp{RunID: stored.RunID, SHA256: stored.SHA256}
}
