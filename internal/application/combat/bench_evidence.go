package combat

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	d "gxb.local/backend/v2/internal/domain/combat"
)

// BenchEvidence is one mismatched job's replayable record
// (CLIENT_BATTLE_DETERMINISTIC_MATH_V1 rule 5): the prepared input the phone
// ran, the seed, the server's reference report and the phone's full report, or
// a null phone report when an older phone never uploaded one.
type BenchEvidence struct {
	BenchID            string          `json:"bench_id"`
	JobIndex           int             `json:"job_index"`
	AttemptID          string          `json:"attempt_id,omitempty"`
	Mode               string          `json:"mode"`
	EngineABI          string          `json:"engine_abi"`
	Seed               [6]uint32       `json:"seed"`
	PreparedInput      json.RawMessage `json:"prepared_input"`
	ServerReport       string          `json:"server_report"`
	ServerReportSHA256 string          `json:"server_report_sha256"`
	PhoneReport        *string         `json:"phone_report"`
	PhoneReportSHA256  string          `json:"phone_report_sha256"`
	ClientOutcome      d.Outcome       `json:"client_outcome"`
	ServerOutcome      d.Outcome       `json:"server_outcome"`
	ClientDraws        uint64          `json:"client_draws"`
	ServerDraws        uint64          `json:"server_draws"`
	ClientReseeds      uint64          `json:"client_reseeds"`
	ServerReseeds      uint64          `json:"server_reseeds"`
}

// BenchEvidenceStore persists evidence under one writable data directory the
// server already owns (the OTA root): one folder per bench and one JSON file
// per mismatched job. An empty Root disables persistence, never a home path.
type BenchEvidenceStore struct {
	Root string
}

// BenchEvidenceRef names one persisted evidence file in the status read.
type BenchEvidenceRef struct {
	JobIndex int    `json:"job_index"`
	Path     string `json:"path"`
}

// Configured reports whether a data directory was composed.
func (store BenchEvidenceStore) Configured() bool { return store.Root != "" }

// Directory is the per-bench folder; the bench id is the hex32 run id.
func (store BenchEvidenceStore) Directory(benchID string) string {
	return filepath.Join(store.Root, benchID)
}

// Path is one job's evidence file.
func (store BenchEvidenceStore) Path(benchID string, index int) string {
	return filepath.Join(store.Directory(benchID), fmt.Sprintf("job-%d.json", index))
}

// Write stores one evidence record atomically. A later phone report overwrites
// the same file through SetPhoneReport.
func (store BenchEvidenceStore) Write(evidence BenchEvidence) error {
	if !store.Configured() {
		return nil
	}
	if !d.ValidBenchID(evidence.BenchID) || evidence.JobIndex < 0 || evidence.JobIndex >= d.BenchMaxJobs {
		return d.ErrInvalid
	}
	raw, err := json.MarshalIndent(evidence, "", "  ")
	if err != nil {
		return err
	}
	return store.writeAtomic(store.Path(evidence.BenchID, evidence.JobIndex), raw)
}

// Read loads one stored evidence record. A missing file answers os.ErrNotExist.
func (store BenchEvidenceStore) Read(benchID string, index int) (BenchEvidence, error) {
	if !store.Configured() {
		return BenchEvidence{}, errBenchEvidenceUnavailable
	}
	if !d.ValidBenchID(benchID) || index < 0 || index >= d.BenchMaxJobs {
		return BenchEvidence{}, d.ErrInvalid
	}
	raw, err := os.ReadFile(store.Path(benchID, index))
	if err != nil {
		return BenchEvidence{}, err
	}
	var evidence BenchEvidence
	if err = json.Unmarshal(raw, &evidence); err != nil {
		return BenchEvidence{}, err
	}
	return evidence, nil
}

// List loads every stored evidence record of one bench in job order. A bench
// with no folder answers an empty slice.
func (store BenchEvidenceStore) List(benchID string) ([]BenchEvidence, error) {
	if !store.Configured() {
		return nil, errBenchEvidenceUnavailable
	}
	if !d.ValidBenchID(benchID) {
		return nil, d.ErrInvalid
	}
	entries, err := os.ReadDir(store.Directory(benchID))
	if errors.Is(err, os.ErrNotExist) {
		return []BenchEvidence{}, nil
	}
	if err != nil {
		return nil, err
	}
	evidences := make([]BenchEvidence, 0, len(entries))
	for _, entry := range entries {
		index, ok := benchEvidenceIndex(entry.Name())
		if !ok {
			continue
		}
		evidence, readErr := store.Read(benchID, index)
		if readErr != nil {
			return nil, readErr
		}
		evidences = append(evidences, evidence)
	}
	sort.Slice(evidences, func(left, right int) bool { return evidences[left].JobIndex < evidences[right].JobIndex })
	return evidences, nil
}

// SetPhoneReport fills the phone's full report into an existing evidence file
// and re-hashes it against the phone hash before writing.
func (store BenchEvidenceStore) SetPhoneReport(benchID string, index int, report []byte, reportSHA256 string) error {
	evidence, err := store.Read(benchID, index)
	if err != nil {
		return err
	}
	if d.ReportHash(report) != reportSHA256 {
		return fmt.Errorf("%w: the assembled report does not hash to the phone's report hash", d.ErrIntegrity)
	}
	text := string(report)
	evidence.PhoneReport = &text
	evidence.PhoneReportSHA256 = reportSHA256
	return store.Write(evidence)
}

func (store BenchEvidenceStore) writeAtomic(path string, raw []byte) error {
	directory := filepath.Dir(path)
	if err := os.MkdirAll(directory, 0o755); err != nil {
		return err
	}
	temp, err := os.CreateTemp(directory, ".job-*.tmp")
	if err != nil {
		return err
	}
	tempName := temp.Name()
	defer os.Remove(tempName)
	if _, err = temp.Write(raw); err != nil {
		temp.Close()
		return err
	}
	if err = temp.Close(); err != nil {
		return err
	}
	return os.Rename(tempName, path)
}

// benchEvidenceIndex reads a job index from a "job-<n>.json" file name.
func benchEvidenceIndex(name string) (int, bool) {
	if !strings.HasPrefix(name, "job-") || !strings.HasSuffix(name, ".json") {
		return 0, false
	}
	index, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(name, "job-"), ".json"))
	if err != nil || index < 0 || index >= d.BenchMaxJobs {
		return 0, false
	}
	return index, true
}

var errBenchEvidenceUnavailable = errors.New("combat: the client bench evidence store is not configured")
