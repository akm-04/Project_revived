package combat

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	d "gxb.local/backend/v2/internal/domain/combat"
)

// CLIENT_BENCH_V2 rule 5: the last 20 finished runs (summary and per-job rows)
// live outside the process under the bench data directory, so the GUI's history
// survives a restart. Older runs and their evidence folders are pruned.
const BenchHistoryKeep = 20

// BenchHistorySummary is one finished run's history row. The GUI chart reads
// TotalWallMS, MeanEngineMS, ResultsPerSecond and Diverged; the table reads the
// rest.
type BenchHistorySummary struct {
	BenchID          string    `json:"bench_id"`
	AccountID        string    `json:"account_id"`
	PlayerID         int64     `json:"player_id"`
	PlayerName       string    `json:"player_name"`
	LogicalServer    int64     `json:"logical_server_id"`
	State            string    `json:"state"`
	EngineABI        string    `json:"engine_abi"`
	StartedAt        time.Time `json:"started_at"`
	FinishedAt       time.Time `json:"finished_at"`
	Battles          int       `json:"battles"`
	Jobs             int       `json:"jobs"`
	Stored           int       `json:"stored"`
	Refusals         int       `json:"refusals"`
	Matches          int       `json:"matches"`
	Diverged         int       `json:"diverged"`
	TotalWallMS      int64     `json:"total_wall_ms"`
	MeanEngineMS     int64     `json:"mean_engine_ms"`
	MedianEngineMS   int64     `json:"median_engine_ms"`
	P95EngineMS      int64     `json:"p95_engine_ms"`
	ResultsPerSecond float64   `json:"results_per_second"`
}

// BenchRunRecord is the persisted form of one finished run: its history row
// plus the full status the detail view renders.
type BenchRunRecord struct {
	Summary BenchHistorySummary `json:"summary"`
	Status  ClientBenchStatus   `json:"status"`
}

// BenchHistoryStore persists one JSON file per finished run. An empty Root
// disables persistence. EvidenceRoot is pruned with its run.
type BenchHistoryStore struct {
	Root         string
	EvidenceRoot string
}

// Configured reports whether a data directory was composed.
func (store BenchHistoryStore) Configured() bool { return store.Root != "" }

// Path is one run's history file.
func (store BenchHistoryStore) Path(benchID string) string {
	return filepath.Join(store.Root, benchID+".json")
}

// Write stores one record atomically and prunes older runs.
func (store BenchHistoryStore) Write(record BenchRunRecord) error {
	if !store.Configured() {
		return nil
	}
	if !d.ValidBenchID(record.Summary.BenchID) {
		return d.ErrInvalid
	}
	raw, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		return err
	}
	if err = os.MkdirAll(store.Root, 0o755); err != nil {
		return err
	}
	temp, err := os.CreateTemp(store.Root, ".run-*.tmp")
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
	if err = os.Rename(tempName, store.Path(record.Summary.BenchID)); err != nil {
		return err
	}
	return store.prune()
}

// Read loads one run's record. A missing file answers os.ErrNotExist.
func (store BenchHistoryStore) Read(benchID string) (BenchRunRecord, error) {
	if !store.Configured() {
		return BenchRunRecord{}, errBenchHistoryUnavailable
	}
	if !d.ValidBenchID(benchID) {
		return BenchRunRecord{}, d.ErrInvalid
	}
	raw, err := os.ReadFile(store.Path(benchID))
	if err != nil {
		return BenchRunRecord{}, err
	}
	var record BenchRunRecord
	if err = json.Unmarshal(raw, &record); err != nil {
		return BenchRunRecord{}, err
	}
	return record, nil
}

// Delete removes one run's history file and its evidence folder. The run's
// job rows live in that one record, so no other run or owner is touched.
func (store BenchHistoryStore) Delete(benchID string) error {
	if !store.Configured() {
		return errBenchHistoryUnavailable
	}
	if !d.ValidBenchID(benchID) {
		return d.ErrInvalid
	}
	err := os.Remove(store.Path(benchID))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return d.ErrBenchUnknownRun
		}
		return err
	}
	if store.EvidenceRoot != "" {
		_ = os.RemoveAll(filepath.Join(store.EvidenceRoot, benchID))
	}
	return nil
}

// List answers every stored summary, newest first.
func (store BenchHistoryStore) List() ([]BenchHistorySummary, error) {
	if !store.Configured() {
		return []BenchHistorySummary{}, nil
	}
	entries, err := os.ReadDir(store.Root)
	if errors.Is(err, os.ErrNotExist) {
		return []BenchHistorySummary{}, nil
	}
	if err != nil {
		return nil, err
	}
	summaries := make([]BenchHistorySummary, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		benchID := strings.TrimSuffix(entry.Name(), ".json")
		record, readErr := store.Read(benchID)
		if readErr != nil {
			continue
		}
		summaries = append(summaries, record.Summary)
	}
	sort.Slice(summaries, func(left, right int) bool { return summaries[left].StartedAt.After(summaries[right].StartedAt) })
	return summaries, nil
}

// prune keeps the newest BenchHistoryKeep runs and removes the rest, including
// each pruned run's evidence folder.
func (store BenchHistoryStore) prune() error {
	summaries, err := store.List()
	if err != nil {
		return err
	}
	for _, summary := range summaries[min(len(summaries), BenchHistoryKeep):] {
		if err = os.Remove(store.Path(summary.BenchID)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if store.EvidenceRoot != "" {
			_ = os.RemoveAll(filepath.Join(store.EvidenceRoot, summary.BenchID))
		}
	}
	return nil
}

// persistLocked writes one run's record. The caller holds the store lock.
func (runs *ClientBenchRuns) persistLocked(run *BenchRun) {
	if runs == nil || run == nil || !runs.History.Configured() {
		return
	}
	if run.FinishedAt.IsZero() {
		run.FinishedAt = runs.startedAt
	}
	status := buildClientBenchStatus(*run, runs.startedAt)
	if runs.Evidence.Configured() {
		status.EvidenceDir = runs.Evidence.Directory(run.ID)
		if evidences, err := runs.Evidence.List(run.ID); err == nil {
			status.Evidence = make([]BenchEvidenceRef, 0, len(evidences))
			for _, evidence := range evidences {
				status.Evidence = append(status.Evidence, BenchEvidenceRef{JobIndex: evidence.JobIndex, Path: runs.Evidence.Path(run.ID, evidence.JobIndex)})
			}
		}
	}
	_ = runs.History.Write(BenchRunRecord{Summary: BenchHistorySummaryOf(status), Status: status})
}

// Persist writes one run's record if it is still in the process store. A run
// that already left the four-run store has nothing to write.
func (runs *ClientBenchRuns) Persist(runID string) {
	if runs == nil {
		return
	}
	runs.mutex.Lock()
	defer runs.mutex.Unlock()
	run, ok := runs.runs[runID]
	if !ok {
		return
	}
	runs.persistLocked(run)
}

// BenchHistorySummaryOf renders one status as its history row.
func BenchHistorySummaryOf(status ClientBenchStatus) BenchHistorySummary {
	return BenchHistorySummary{
		BenchID: status.BenchID, AccountID: status.AccountID, PlayerID: status.PlayerID, PlayerName: status.PlayerName,
		LogicalServer: status.LogicalServer, State: status.State, EngineABI: status.EngineABI,
		StartedAt: status.StartedAt, FinishedAt: status.FinishedAt, Battles: status.Battles, Jobs: status.JobCount,
		Stored: status.Done, Refusals: status.Declined, Matches: status.Matches, Diverged: status.Mismatches,
		TotalWallMS: status.Delivery.totalWallMS(), MeanEngineMS: status.ClientEngine.MeanMS,
		MedianEngineMS: status.ClientEngine.MedianMS, P95EngineMS: status.ClientEngine.P95MS,
		ResultsPerSecond: status.Delivery.resultsPerSecond(),
	}
}

// totalWallMS reads the input-arrival wall time of a delivery status.
func (status *BenchDeliveryStatus) totalWallMS() int64 {
	if status == nil {
		return 0
	}
	return status.TotalWallMS
}

// resultsPerSecond reads the stored-results rate of a delivery status.
func (status *BenchDeliveryStatus) resultsPerSecond() float64 {
	if status == nil {
		return 0
	}
	return status.ResultsPerSecond
}

var (
	errBenchHistoryUnavailable = errors.New("combat: the client bench history store is not configured")
	// errBenchStillRunning refuses a delete of a run that may still be live.
	errBenchStillRunning = errors.New("combat: the bench run is still running")
)

// deletableBenchState answers whether a recorded run is finished. READY is
// both a live run waiting on the phone and the final state of runs recorded
// before DONE existed, so it is finished only when this process no longer
// holds the run.
func deletableBenchState(state string, heldByProcess bool) bool {
	switch state {
	case string(d.BenchDone), string(d.BenchTimedOut), string(d.BenchFailed):
		return true
	case string(d.BenchReady):
		return !heldByProcess
	}
	return false
}

// Delete removes one finished bench run and its job rows from the bench
// history store, then drops the same run from the process store if it is still
// there. The state is checked before the first removal, so a refusal changes
// nothing.
func (service ClientBenchService) Delete(benchID string) error {
	if service.Runs == nil || !service.Runs.History.Configured() {
		return errBenchHistoryUnavailable
	}
	if !d.ValidBenchID(benchID) {
		return d.ErrInvalid
	}
	record, err := service.Runs.History.Read(benchID)
	if errors.Is(err, os.ErrNotExist) {
		return d.ErrBenchUnknownRun
	}
	if err != nil {
		return err
	}
	_, held := service.Runs.Get(benchID)
	if !deletableBenchState(record.Summary.State, held) {
		return errBenchStillRunning
	}
	if err = service.Runs.History.Delete(benchID); err != nil {
		return err
	}
	service.Runs.Delete(benchID)
	return nil
}
