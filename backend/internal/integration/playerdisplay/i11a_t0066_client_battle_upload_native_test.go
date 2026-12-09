//go:build postgres

package playerdisplay_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	pg "gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/combatstore"
	combat "gxb.local/backend/v2/internal/application/combat"
	app "gxb.local/backend/v2/internal/application/topfloor"
	d "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/ids"
)

// t0066Fixture is one flagged TOP_FLOOR player with a genuine client-stream
// attempt. The attempt's own resolve is stalled, so its frozen snapshot is the
// source every fixture attempt shares; MID 9901 issue is a later leaf, so the
// job rows below are inserted through the production InsertClientJobTx.
type t0066Fixture struct {
	pool    *pg.Pool
	driver  combat.Service
	actor   identity.ActorContext
	report  []byte
	attempt d.Attempt
}

func newT0066Fixture(t *testing.T) *t0066Fixture {
	t.Helper()
	p := pool(t)
	// This fixture's upload and expiry cases predate the NONE factory fallback
	// and assert today's SERVER fallback; the new default is covered by T0117.
	t0069Route(t, p, func(tuning *d.RouteTuning) {
		tuning.Fallback = d.RouteFallbackServer
	})
	server := rankingServer(t, p)
	base := topFloorService(t, p)
	driver, ok := base.Combat.(combat.Service)
	if !ok {
		t.Fatalf("topfloor combat service is %T", base.Combat)
	}
	driver.Modes = t0063FlaggedModes(d.ModeTopFloor)
	flagged := base
	flagged.Combat = driver
	actor, _, ref := topFloorPlayer(t, p, server)
	view, err := flagged.Load(ctx, actor, op())
	if err != nil {
		t.Fatal(err)
	}
	if err = flagged.SaveDefense(ctx, actor, []int64{ref.PartnerID}, 0, op()); err != nil {
		t.Fatal(err)
	}
	command := app.StartCommand{Formation: []int64{ref.PartnerID}, Enemy: view.Enemies[0].Occupant.TableID()}
	stalled := flagged
	stalled.Combat = stalledCombat{driver}
	if _, err = stalled.Start(ctx, actor, command, op()); err != nil {
		t.Fatalf("stalled START: %v", err)
	}
	id, trust, policy := t0063AttemptRow(t, p, int64(actor.PlayerID), "TOP_FLOOR")
	if trust != d.ServerIssuedClientOrServer.ID || policy != d.ClientEntropyPolicyVersion {
		t.Fatalf("attempt trust=%s policy=%s", trust, policy)
	}
	attemptID, err := ids.ParseUUID(id)
	if err != nil {
		t.Fatal(err)
	}
	report, err := os.ReadFile("../../../internal/domain/combat/replayschema/testdata/valid/top_floor_native.json")
	if err != nil {
		t.Fatal(err)
	}
	f := &t0066Fixture{pool: p, driver: driver, actor: actor, report: report}
	f.attempt = t0066ReadAttempt(t, p, attemptID)
	return f
}

func t0066ReadAttempt(t *testing.T, p *pg.Pool, id ids.UUID) d.Attempt {
	t.Helper()
	attempt, found, err := (combatstore.Store{}).ReadAttemptTx(ctx, p, id)
	if err != nil || !found {
		t.Fatalf("attempt %s found=%v err=%v", id, found, err)
	}
	return attempt
}

// newAttempt stores one fence fixture attempt on the real frozen snapshot: it
// carries the flagged mode's client trust and stream so the upload fence sees
// the row a real START writes, without spending another ticket or ladder slot.
func (f *t0066Fixture) newAttempt(t *testing.T, terminal bool) d.Attempt {
	t.Helper()
	id := uuid()
	locator := d.Locator{DomainKind: "TOP_FLOOR", AuthorityScope: "t0066", DomainLocator: "t0066/" + id.String()}
	exec(t, f.pool, `INSERT INTO combat_locator_roots(domain_kind,authority_scope,domain_locator)VALUES($1,$2,$3)`, locator.DomainKind, locator.AuthorityScope, locator.DomainLocator)
	status, state := "PENDING", "STAGED"
	var terminalKind, terminalAt, receipt any
	if terminal {
		status, state = "PERMANENT_FAILED", "TERMINAL"
		now := time.Now().UTC()
		terminalKind, terminalAt, receipt = "T0066_SETTLED", now, "t0066-terminal-"+id.String()
	}
	exec(t, f.pool, `INSERT INTO combat_attempts(attempt_id,domain_kind,authority_scope,domain_locator,actor_player_id,gameplay_context_id,generation_ref,start_fingerprint,trust_profile_id,trust_profile_version,snapshot_hash,rules_corpus_version,entropy_policy_version,entropy_key_version,resolver_status,state,started_at,result_deadline,state_version,terminal_kind,terminal_at,semantic_receipt_id,replay_response)
VALUES($1,$2,$3,$4,$5,$6,$7,$8,'SERVER_ISSUED_CLIENT_OR_SERVER_V1',1,$9,$10,'MRG32K3A_CLIENT_V1',$11,$12,$13,clock_timestamp()-interval '1 minute',clock_timestamp()+interval '1 hour',1,$14,$15,$16,'STORED_REPORT')`,
		id.String(), locator.DomainKind, locator.AuthorityScope, locator.DomainLocator, int64(f.actor.PlayerID), f.actor.ContextID.UUID().String(), "t0066-generation/"+id.String(), strings.Repeat("a", 64),
		f.attempt.SnapshotHash, f.attempt.RulesCorpusID, f.attempt.EntropyKeyVersion, status, state, terminalKind, terminalAt, receipt)
	return t0066ReadAttempt(t, f.pool, id)
}

func (f *t0066Fixture) issueJob(t *testing.T, attempt d.Attempt, deadline time.Time) d.ClientJob {
	t.Helper()
	job := d.ClientJob{AttemptID: attempt.ID, Mode: string(d.ModeTopFloor), EngineABI: "GXB_CLIENT_ENGINE_V1",
		CorpusID: attempt.RulesCorpusID, TransformID: "T0066_TEST_TRANSFORM_V1", SnapshotHash: attempt.SnapshotHash,
		PreparedInputHash: strings.Repeat("c", 64), StreamPolicy: d.ClientEntropyPolicyVersion, Seed: [6]uint32{11, 22, 33, 44, 55, 66},
		IssuedAt: deadline.Add(-time.Minute), Deadline: deadline, State: d.ClientJobIssued, DeviceID: "t0066-device"}
	transaction := clientBattleTransaction(t, f.pool)
	if err := (combatstore.Store{}).InsertClientJobTx(ctx, transaction, job); err != nil {
		t.Fatal(err)
	}
	if err := transaction.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	return job
}

func t0066Job(t *testing.T, p *pg.Pool, attempt ids.UUID) d.ClientJob {
	t.Helper()
	job, found, err := lockClientBattleJob(t, p, attempt)
	if err != nil || !found {
		t.Fatalf("job %s found=%v err=%v", attempt, found, err)
	}
	return job
}

func (f *t0066Fixture) uploaded(attempt d.Attempt, engineABI, corpusID string, frames int64, reportError bool) combat.ClientUpload {
	return combat.ClientUpload{AttemptID: attempt.ID, EngineABI: engineABI, CorpusID: corpusID, EngineMS: 250,
		Result: combat.ClientUploadUploaded, Outcome: d.Outcome{Star: 1, Frames: frames, ReportError: reportError}, Report: f.report, Draws: 7, Reseeds: 1}
}

func (f *t0066Fixture) declined(attempt d.Attempt, job d.ClientJob, reason d.DeclineReason) combat.ClientUpload {
	return combat.ClientUpload{AttemptID: attempt.ID, EngineABI: job.EngineABI, CorpusID: job.CorpusID, EngineMS: 90,
		Result: combat.ClientUploadDeclined, DeclineReason: reason}
}

func (f *t0066Fixture) upload(t *testing.T, upload combat.ClientUpload) (combat.ClientUploadState, error) {
	t.Helper()
	return f.driver.UploadClientResult(ctx, f.actor, f.actor.ContextID.UUID(), upload)
}

func t0066Settle(t *testing.T, p *pg.Pool, driver combat.Service, attempt d.Attempt) {
	t.Helper()
	transaction := clientBattleTransaction(t, p)
	request := combat.TerminalRequest{Locator: attempt.Locator, GenerationRef: attempt.GenerationRef, TerminalKind: "T0066_SETTLED",
		SemanticReceiptID: "t0066-receipt-" + attempt.ID.String(), At: time.Now().UTC()}
	if _, err := driver.TerminalTx(ctx, transaction, request); err != nil {
		t.Fatal(err)
	}
	if err := transaction.Commit(ctx); err != nil {
		t.Fatal(err)
	}
}

func t0066WorkerOutput(corpus string, report []byte) combat.WorkerOutput {
	return combat.WorkerOutput{CorpusID: corpus, Outcome: d.Outcome{Star: 1, Frames: 7}, Report: report, EntropyDraws: 3}
}

type t0066CountingWorker struct {
	calls  int64
	corpus string
	report []byte
}

func (w *t0066CountingWorker) Resolve(context.Context, []byte, string, [32]byte) (combat.WorkerOutput, error) {
	atomic.AddInt64(&w.calls, 1)
	return t0066WorkerOutput(w.corpus, w.report), nil
}

type t0066BarrierWorker struct {
	started chan struct{}
	release chan struct{}
	once    sync.Once
	corpus  string
	report  []byte
}

func newT0066BarrierWorker(corpus string, report []byte) *t0066BarrierWorker {
	return &t0066BarrierWorker{started: make(chan struct{}), release: make(chan struct{}), corpus: corpus, report: report}
}

func (w *t0066BarrierWorker) Resolve(context.Context, []byte, string, [32]byte) (combat.WorkerOutput, error) {
	w.once.Do(func() { close(w.started) })
	<-w.release
	return t0066WorkerOutput(w.corpus, w.report), nil
}

// TestT0066ClientBattleUploadFenceNative walks ruling 5's winner fence through
// the production transaction, store and resolution codec: stored/idempotent,
// replay after settlement, equal star with different frames, report_error,
// foreign and terminal refusals, decline/expiry/schema fallbacks, restart, and
// both worker-vs-upload orderings.
func TestT0066ClientBattleUploadFenceNative(t *testing.T) {
	f := newT0066Fixture(t)
	store := combatstore.Store{}

	t.Run("stored lost ack and replay after settlement", func(t *testing.T) {
		job := f.issueJob(t, f.attempt, time.Now().UTC().Add(30*time.Second))
		upload := f.uploaded(f.attempt, job.EngineABI, job.CorpusID, 100, false)
		state, err := f.upload(t, upload)
		if err != nil || state != combat.ClientUploadStored {
			t.Fatalf("upload state=%q err=%v", state, err)
		}
		attempt := t0066ReadAttempt(t, f.pool, f.attempt.ID)
		if attempt.State != d.ResolutionReady || attempt.ResolutionHash == "" {
			t.Fatalf("attempt after upload state=%s hash=%q", attempt.State, attempt.ResolutionHash)
		}
		stored, report, err := store.ReadResolutionTx(ctx, f.pool, attempt.ResolutionHash)
		if err != nil {
			t.Fatal(err)
		}
		if stored.EvidenceVersion != d.ResolutionEvidenceV2 || stored.Producer != d.ProducerClientEngineV1 ||
			stored.StreamPolicy != d.ClientEntropyPolicyVersion || stored.EngineABI != job.EngineABI || stored.Outcome != upload.Outcome {
			t.Fatalf("stored client resolution %+v", stored)
		}
		if string(report) != string(f.report) {
			t.Fatal("stored report bytes moved")
		}
		jobState := t0066Job(t, f.pool, f.attempt.ID)
		if jobState.State != d.ClientJobUploaded || jobState.EngineMS != upload.EngineMS || jobState.DeviceID != "t0066-device" {
			t.Fatalf("uploaded job %+v", jobState)
		}
		if scalar(t, f.pool, `SELECT count(*) FROM combat_resolutions WHERE attempt_id=$1`, f.attempt.ID.String()) != 1 {
			t.Fatal("upload wrote more than one resolution")
		}

		// Lost acknowledgement: the same complete identity answers IDEMPOTENT.
		state, err = f.upload(t, upload)
		if err != nil || state != combat.ClientUploadIdempotent {
			t.Fatalf("lost-ack replay state=%q err=%v", state, err)
		}

		// The stock re-send replays the stored client result; no worker runs.
		replayWorker := &t0066CountingWorker{corpus: f.attempt.RulesCorpusID, report: f.report}
		replaying := f.driver
		replaying.Worker = replayWorker
		resolved, err := replaying.Resolve(ctx, op(), f.attempt.ID)
		if err != nil || resolved.Producer() != d.ProducerClientEngineV1 || resolved.Resolution.EvidenceVersion != d.ResolutionEvidenceV2 ||
			resolved.Resolution.Outcome != upload.Outcome || string(resolved.Report) != string(f.report) || replayWorker.calls != 0 {
			t.Fatalf("stock replay producer=%s state=%+v calls=%d err=%v", resolved.Producer(), resolved.Resolution.Outcome, replayWorker.calls, err)
		}

		// Replay after settlement still answers the same identity, never a flip.
		t0066Settle(t, f.pool, f.driver, f.attempt)
		if settled := t0066ReadAttempt(t, f.pool, f.attempt.ID); settled.State != d.Terminal || settled.ResolutionHash == "" {
			t.Fatalf("settled attempt %+v", settled)
		}
		state, err = f.upload(t, upload)
		if err != nil || state != combat.ClientUploadIdempotent {
			t.Fatalf("post-settlement replay state=%q err=%v", state, err)
		}
		if _, err = f.driver.Resolve(ctx, op(), f.attempt.ID); err != nil {
			t.Fatalf("post-settlement stock replay: %v", err)
		}
		changed := upload
		changed.Outcome.Frames = 101
		if states, conflict := f.upload(t, changed); !errors.Is(conflict, combat.ErrClientBattleConflict) || states != "" {
			t.Fatalf("different frames state=%q err=%v", states, conflict)
		}
		if kept := t0066ReadAttempt(t, f.pool, f.attempt.ID); kept.ResolutionHash != attempt.ResolutionHash {
			t.Fatal("a conflicted upload flipped the stored resolution")
		}
	})

	t.Run("equal star different frames are different identities", func(t *testing.T) {
		first, second := f.newAttempt(t, false), f.newAttempt(t, false)
		firstJob := f.issueJob(t, first, time.Now().UTC().Add(30*time.Second))
		secondJob := f.issueJob(t, second, time.Now().UTC().Add(30*time.Second))
		firstUpload := f.uploaded(first, firstJob.EngineABI, firstJob.CorpusID, 100, false)
		secondUpload := f.uploaded(second, secondJob.EngineABI, secondJob.CorpusID, 101, false)
		if state, err := f.upload(t, firstUpload); err != nil || state != combat.ClientUploadStored {
			t.Fatalf("first upload state=%q err=%v", state, err)
		}
		if state, err := f.upload(t, secondUpload); err != nil || state != combat.ClientUploadStored {
			t.Fatalf("second upload state=%q err=%v", state, err)
		}
		firstHash := t0066ReadAttempt(t, f.pool, first.ID).ResolutionHash
		secondHash := t0066ReadAttempt(t, f.pool, second.ID).ResolutionHash
		if firstHash == secondHash || firstHash == "" || secondHash == "" {
			t.Fatalf("equal star, different frames shared identity %q %q", firstHash, secondHash)
		}
		framesSwapped := firstUpload
		framesSwapped.Outcome.Frames = secondUpload.Outcome.Frames
		if _, err := f.upload(t, framesSwapped); !errors.Is(err, combat.ErrClientBattleConflict) {
			t.Fatalf("frames changed within one attempt: %v", err)
		}
		if state, err := f.upload(t, firstUpload); err != nil || state != combat.ClientUploadIdempotent {
			t.Fatalf("original frames replay state=%q err=%v", state, err)
		}
	})

	for _, reportError := range []bool{false, true} {
		reportError := reportError
		t.Run("report_error round trip", func(t *testing.T) {
			attempt := f.newAttempt(t, false)
			job := f.issueJob(t, attempt, time.Now().UTC().Add(30*time.Second))
			upload := f.uploaded(attempt, job.EngineABI, job.CorpusID, 42, reportError)
			if state, err := f.upload(t, upload); err != nil || state != combat.ClientUploadStored {
				t.Fatalf("upload state=%q err=%v", state, err)
			}
			stored, _, err := store.ReadResolutionTx(ctx, f.pool, t0066ReadAttempt(t, f.pool, attempt.ID).ResolutionHash)
			if err != nil || stored.Outcome.ReportError != reportError {
				t.Fatalf("stored report_error=%v err=%v", stored.Outcome.ReportError, err)
			}
			resolved, err := f.driver.Resolve(ctx, op(), attempt.ID)
			if err != nil || resolved.Resolution.Outcome.ReportError != reportError {
				t.Fatalf("replayed report_error=%v err=%v", resolved.Resolution.Outcome.ReportError, err)
			}
		})
	}

	t.Run("foreign upload changes nothing", func(t *testing.T) {
		attempt := f.newAttempt(t, false)
		job := f.issueJob(t, attempt, time.Now().UTC().Add(30*time.Second))
		foreign, _ := playerRoot(t, f.pool, f.actor.LogicalServerID)
		upload := f.uploaded(attempt, job.EngineABI, job.CorpusID, 10, false)
		if state, err := f.driver.UploadClientResult(ctx, foreign, f.actor.ContextID.UUID(), upload); !errors.Is(err, combat.ErrClientBattleForbidden) || state != "" {
			t.Fatalf("foreign actor state=%q err=%v", state, err)
		}
		if state, err := f.driver.UploadClientResult(ctx, f.actor, uuid(), upload); !errors.Is(err, combat.ErrClientBattleForbidden) || state != "" {
			t.Fatalf("foreign context state=%q err=%v", state, err)
		}
		missing := upload
		missing.AttemptID = uuid()
		if state, err := f.upload(t, missing); !errors.Is(err, combat.ErrClientBattleForbidden) || state != "" {
			t.Fatalf("missing attempt state=%q err=%v", state, err)
		}
		if jobState := t0066Job(t, f.pool, attempt.ID); jobState.State != d.ClientJobIssued {
			t.Fatalf("foreign upload moved the job to %s", jobState.State)
		}
		if stored := t0066ReadAttempt(t, f.pool, attempt.ID); stored.State != d.Staged || stored.ResolutionHash != "" {
			t.Fatalf("foreign upload moved the attempt to %s/%q", stored.State, stored.ResolutionHash)
		}
		if scalar(t, f.pool, `SELECT count(*) FROM combat_resolutions WHERE attempt_id=$1`, attempt.ID.String()) != 0 {
			t.Fatal("foreign upload stored a resolution")
		}
	})

	t.Run("terminal without resolution conflicts", func(t *testing.T) {
		attempt := f.newAttempt(t, true)
		upload := combat.ClientUpload{AttemptID: attempt.ID, EngineABI: "GXB_CLIENT_ENGINE_V1", CorpusID: attempt.RulesCorpusID,
			EngineMS: 10, Result: combat.ClientUploadUploaded, Outcome: d.Outcome{Star: 1, Frames: 5}, Report: f.report, Draws: 1}
		if state, err := f.upload(t, upload); !errors.Is(err, combat.ErrClientBattleConflict) || state != "" {
			t.Fatalf("terminal refusal state=%q err=%v", state, err)
		}
		if stored := t0066ReadAttempt(t, f.pool, attempt.ID); stored.State != d.Terminal || stored.ResolutionHash != "" {
			t.Fatalf("terminal-without-resolution was reopened: %+v", stored)
		}
	})

	t.Run("decline then upload", func(t *testing.T) {
		attempt := f.newAttempt(t, false)
		job := f.issueJob(t, attempt, time.Now().UTC().Add(30*time.Second))
		if state, err := f.upload(t, f.declined(attempt, job, d.DeclineTimeout)); err != nil || state != combat.ClientUploadStateDeclined {
			t.Fatalf("decline state=%q err=%v", state, err)
		}
		declined := t0066Job(t, f.pool, attempt.ID)
		if declined.State != d.ClientJobDeclined || declined.Fallback != d.ClientBattleFallbackServer || declined.DeclineReason != d.DeclineTimeout || declined.EngineMS != 90 {
			t.Fatalf("declined job %+v", declined)
		}
		if scalar(t, f.pool, `SELECT count(*) FROM combat_resolutions WHERE attempt_id=$1`, attempt.ID.String()) != 0 {
			t.Fatal("a decline stored a resolution")
		}
		late := f.uploaded(attempt, job.EngineABI, job.CorpusID, 100, false)
		if state, err := f.upload(t, late); !errors.Is(err, combat.ErrClientBattleConflict) || state != "" {
			t.Fatalf("upload after decline state=%q err=%v", state, err)
		}
	})

	t.Run("upload then decline", func(t *testing.T) {
		attempt := f.newAttempt(t, false)
		job := f.issueJob(t, attempt, time.Now().UTC().Add(30*time.Second))
		if state, err := f.upload(t, f.uploaded(attempt, job.EngineABI, job.CorpusID, 100, false)); err != nil || state != combat.ClientUploadStored {
			t.Fatalf("upload state=%q err=%v", state, err)
		}
		if state, err := f.upload(t, f.declined(attempt, job, d.DeclineTimeout)); !errors.Is(err, combat.ErrClientBattleConflict) || state != "" {
			t.Fatalf("decline after upload state=%q err=%v", state, err)
		}
		if kept := t0066Job(t, f.pool, attempt.ID); kept.State != d.ClientJobUploaded || kept.Fallback != "" {
			t.Fatalf("a decline flipped the uploaded job: %+v", kept)
		}
	})

	t.Run("expiry then server fallback", func(t *testing.T) {
		attempt := f.newAttempt(t, false)
		job := f.issueJob(t, attempt, time.Now().UTC().Add(-30*time.Second))
		if state, err := f.upload(t, f.uploaded(attempt, job.EngineABI, job.CorpusID, 100, false)); !errors.Is(err, combat.ErrClientBattleExpired) || state != "" {
			t.Fatalf("late upload state=%q err=%v", state, err)
		}
		expired := t0066Job(t, f.pool, attempt.ID)
		if expired.State != d.ClientJobExpired || expired.Fallback != d.ClientBattleFallbackServer {
			t.Fatalf("late job %+v", expired)
		}
		if scalar(t, f.pool, `SELECT count(*) FROM combat_resolutions WHERE attempt_id=$1`, attempt.ID.String()) != 0 {
			t.Fatal("a late upload stored a resolution")
		}
		worker := &t0066CountingWorker{corpus: attempt.RulesCorpusID, report: f.report}
		fallback := f.driver
		fallback.Worker = worker
		resolved, err := fallback.Resolve(ctx, op(), attempt.ID)
		if err != nil {
			t.Fatalf("server fallback: %v", err)
		}
		if worker.calls != 1 || resolved.Resolution.EvidenceVersion != d.ResolutionEvidenceV2 || resolved.Resolution.StreamPolicy != d.ClientEntropyPolicyVersion || resolved.Producer() != d.ProducerServerWorkerV1 {
			t.Fatalf("fallback ran=%d resolution=%+v", worker.calls, resolved.Resolution)
		}
		hash, _, err := resolved.Resolution.CanonicalResolution(resolved.Resolution.EvidenceVersion)
		if err != nil || hash != resolved.Attempt.ResolutionHash {
			t.Fatalf("server evidence moved: %s %v", hash, err)
		}
		if state, err := f.upload(t, f.uploaded(attempt, job.EngineABI, job.CorpusID, 100, false)); !errors.Is(err, combat.ErrClientBattleExpired) || state != "" {
			t.Fatalf("upload after server resolution state=%q err=%v", state, err)
		}
	})

	t.Run("invalid report falls back and stores no blob", func(t *testing.T) {
		attempt := f.newAttempt(t, false)
		job := f.issueJob(t, attempt, time.Now().UTC().Add(30*time.Second))
		invalid := f.uploaded(attempt, job.EngineABI, job.CorpusID, 100, false)
		invalid.Report = []byte("{}")
		if state, err := f.upload(t, invalid); !errors.Is(err, combat.ErrClientBattleInvalid) || state != "" {
			t.Fatalf("invalid report state=%q err=%v", state, err)
		}
		declined := t0066Job(t, f.pool, attempt.ID)
		if declined.State != d.ClientJobDeclined || declined.Fallback != d.ClientBattleFallbackServer || declined.DeclineReason != d.DeclineRuntimeError || declined.EngineMS != invalid.EngineMS {
			t.Fatalf("invalid-report job %+v", declined)
		}
		if scalar(t, f.pool, `SELECT count(*) FROM combat_resolutions WHERE attempt_id=$1`, attempt.ID.String()) != 0 {
			t.Fatal("the rejected report stored a resolution")
		}
		if scalar(t, f.pool, `SELECT count(*) FROM combat_report_blobs WHERE report_sha256=$1`, d.ReportHash(invalid.Report)) != 0 {
			t.Fatal("the rejected report stored a blob")
		}
		if state, err := f.upload(t, f.uploaded(attempt, job.EngineABI, job.CorpusID, 100, false)); !errors.Is(err, combat.ErrClientBattleConflict) || state != "" {
			t.Fatalf("valid upload after an invalid one state=%q err=%v", state, err)
		}
	})

	t.Run("restart with an issued job", func(t *testing.T) {
		attempt := f.newAttempt(t, false)
		job := f.issueJob(t, attempt, time.Now().UTC().Add(30*time.Second))
		restarted := f.driver
		restarted.Worker = &t0066CountingWorker{corpus: attempt.RulesCorpusID, report: f.report}
		state, err := restarted.UploadClientResult(ctx, f.actor, f.actor.ContextID.UUID(), f.uploaded(attempt, job.EngineABI, job.CorpusID, 100, false))
		if err != nil || state != combat.ClientUploadStored {
			t.Fatalf("restarted upload state=%q err=%v", state, err)
		}
	})

	t.Run("background caller meets an issued job", func(t *testing.T) {
		attempt := f.newAttempt(t, false)
		job := f.issueJob(t, attempt, time.Now().UTC().Add(30*time.Second))
		worker := &t0066CountingWorker{corpus: attempt.RulesCorpusID, report: f.report}
		background := f.driver
		background.Worker = worker
		if _, err := background.Resolve(ctx, op(), attempt.ID); !errors.Is(err, d.ErrNotReady) {
			t.Fatalf("background resolve: %v", err)
		}
		if worker.calls != 0 {
			t.Fatalf("background caller dispatched %d workers beside an issued job", worker.calls)
		}
		if jobState := t0066Job(t, f.pool, attempt.ID); jobState.State != d.ClientJobIssued || jobState.Fallback != "" {
			t.Fatalf("background caller moved the job: %+v", jobState)
		}
		if state, err := f.upload(t, f.uploaded(attempt, job.EngineABI, job.CorpusID, 100, false)); err != nil || state != combat.ClientUploadStored {
			t.Fatalf("foreground upload state=%q err=%v", state, err)
		}
	})

	t.Run("foreground first: upload wins while the worker is in flight", func(t *testing.T) {
		attempt := f.newAttempt(t, false)
		worker := newT0066BarrierWorker(attempt.RulesCorpusID, f.report)
		service := f.driver
		service.Worker = worker
		done := make(chan struct{})
		var resolveErr error
		go func() {
			defer close(done)
			_, resolveErr = service.Resolve(ctx, op(), attempt.ID)
		}()
		<-worker.started
		job := f.issueJob(t, attempt, time.Now().UTC().Add(30*time.Second))
		if state, err := f.upload(t, f.uploaded(attempt, job.EngineABI, job.CorpusID, 100, false)); err != nil || state != combat.ClientUploadStored {
			t.Fatalf("in-flight upload state=%q err=%v", state, err)
		}
		close(worker.release)
		<-done
		if !errors.Is(resolveErr, d.ErrIntegrity) {
			t.Fatalf("losing worker insert err=%v", resolveErr)
		}
		stored := t0066ReadAttempt(t, f.pool, attempt.ID)
		if stored.State != d.ResolutionReady {
			t.Fatalf("losing worker changed the attempt to %s", stored.State)
		}
		resolution, _, err := store.ReadResolutionTx(ctx, f.pool, stored.ResolutionHash)
		if err != nil || resolution.Producer != d.ProducerClientEngineV1 {
			t.Fatalf("stored evidence after the race %+v %v", resolution, err)
		}
		if jobState := t0066Job(t, f.pool, attempt.ID); jobState.State != d.ClientJobUploaded {
			t.Fatalf("job after the race %+v", jobState)
		}
	})

	t.Run("background first: the worker at the deadline wins", func(t *testing.T) {
		attempt := f.newAttempt(t, false)
		job := f.issueJob(t, attempt, time.Now().UTC().Add(-30*time.Second))
		worker := newT0066BarrierWorker(attempt.RulesCorpusID, f.report)
		service := f.driver
		service.Worker = worker
		done := make(chan struct{})
		var resolved combat.Resolved
		var resolveErr error
		go func() {
			defer close(done)
			resolved, resolveErr = service.Resolve(ctx, op(), attempt.ID)
		}()
		<-worker.started
		if state, err := f.upload(t, f.uploaded(attempt, job.EngineABI, job.CorpusID, 100, false)); !errors.Is(err, combat.ErrClientBattleExpired) || state != "" {
			t.Fatalf("upload beside the expiring worker state=%q err=%v", state, err)
		}
		if jobState := t0066Job(t, f.pool, attempt.ID); jobState.State != d.ClientJobExpired || jobState.Fallback != d.ClientBattleFallbackServer {
			t.Fatalf("expired job %+v", jobState)
		}
		close(worker.release)
		<-done
		if resolveErr != nil || resolved.Resolution.EvidenceVersion != d.ResolutionEvidenceV2 || resolved.Resolution.StreamPolicy != d.ClientEntropyPolicyVersion || resolved.Producer() != d.ProducerServerWorkerV1 {
			t.Fatalf("worker resolution %+v err=%v", resolved.Resolution, resolveErr)
		}
		if state, err := f.upload(t, f.uploaded(attempt, job.EngineABI, job.CorpusID, 100, false)); !errors.Is(err, combat.ErrClientBattleExpired) || state != "" {
			t.Fatalf("upload after the worker won state=%q err=%v", state, err)
		}
	})

	t.Run("worker store then upload", func(t *testing.T) {
		attempt := f.newAttempt(t, false)
		job := f.issueJob(t, attempt, time.Now().UTC().Add(-30*time.Second))
		worker := &t0066CountingWorker{corpus: attempt.RulesCorpusID, report: f.report}
		service := f.driver
		service.Worker = worker
		resolved, err := service.Resolve(ctx, op(), attempt.ID)
		if err != nil || worker.calls != 1 || resolved.Resolution.EvidenceVersion != d.ResolutionEvidenceV2 || resolved.Resolution.StreamPolicy != d.ClientEntropyPolicyVersion {
			t.Fatalf("worker resolution %+v calls=%d err=%v", resolved.Resolution, worker.calls, err)
		}
		if state, err := f.upload(t, f.uploaded(attempt, job.EngineABI, job.CorpusID, 100, false)); !errors.Is(err, combat.ErrClientBattleExpired) || state != "" {
			t.Fatalf("upload after the worker stored state=%q err=%v", state, err)
		}
		if kept := t0066ReadAttempt(t, f.pool, attempt.ID); kept.ResolutionHash != resolved.Attempt.ResolutionHash {
			t.Fatal("an expired upload flipped the server resolution")
		}
	})

	t.Run("no job row behaves as today", func(t *testing.T) {
		attempt := f.newAttempt(t, false)
		worker := &t0066CountingWorker{corpus: attempt.RulesCorpusID, report: f.report}
		service := f.driver
		service.Worker = worker
		resolved, err := service.Resolve(ctx, op(), attempt.ID)
		if err != nil || worker.calls != 1 || resolved.Resolution.EvidenceVersion != d.ResolutionEvidenceV2 || resolved.Resolution.StreamPolicy != d.ClientEntropyPolicyVersion {
			t.Fatalf("jobless resolve calls=%d resolution=%+v err=%v", worker.calls, resolved.Resolution, err)
		}
		if job, found, err := lockClientBattleJob(t, f.pool, attempt.ID); err != nil || found {
			t.Fatalf("jobless attempt gained a job: %+v %v", job, err)
		}
	})
}

// TestT0066ServerResolutionRecordsFrozenStreamNative proves A245: a server
// result of an MRG-frozen attempt is version-2 evidence carrying that policy
// and the server producer, while a legacy HMAC attempt keeps the frozen
// version-1 bytes and hash.
func TestT0066ServerResolutionRecordsFrozenStreamNative(t *testing.T) {
	store := combatstore.Store{}

	t.Run("flagged attempt stores v2 with its frozen MRG policy", func(t *testing.T) {
		f := newT0066Fixture(t)
		worker := &t0066CountingWorker{corpus: f.attempt.RulesCorpusID, report: f.report}
		driver := f.driver
		driver.Worker = worker
		resolved, err := driver.Resolve(ctx, op(), f.attempt.ID)
		if err != nil {
			t.Fatal(err)
		}
		if worker.calls != 1 || resolved.Resolution.EvidenceVersion != d.ResolutionEvidenceV2 ||
			resolved.Resolution.StreamPolicy != d.ClientEntropyPolicyVersion || resolved.Resolution.Producer != d.ProducerServerWorkerV1 ||
			resolved.Resolution.EngineABI != d.EngineABINone {
			t.Fatalf("server resolution ran=%d %+v", worker.calls, resolved.Resolution)
		}
		hash, _, err := resolved.Resolution.CanonicalResolution(d.ResolutionEvidenceV2)
		if err != nil || hash != resolved.Attempt.ResolutionHash {
			t.Fatalf("versioned evidence hash %q stored %q err=%v", hash, resolved.Attempt.ResolutionHash, err)
		}
		stored, report, err := store.ReadResolutionTx(ctx, f.pool, resolved.Attempt.ResolutionHash)
		if err != nil || stored.EvidenceVersion != d.ResolutionEvidenceV2 || stored.StreamPolicy != d.ClientEntropyPolicyVersion ||
			stored.Producer != d.ProducerServerWorkerV1 || !bytes.Equal(report, f.report) {
			t.Fatalf("stored resolution %+v report matches=%v err=%v", stored, bytes.Equal(report, f.report), err)
		}
		replayed, err := driver.Resolve(ctx, op(), f.attempt.ID)
		if err != nil || replayed.Resolution.EvidenceVersion != d.ResolutionEvidenceV2 ||
			replayed.Resolution.StreamPolicy != d.ClientEntropyPolicyVersion || worker.calls != 1 {
			t.Fatalf("replay resolution %+v calls=%d err=%v", replayed.Resolution, worker.calls, err)
		}
	})

	t.Run("legacy attempt keeps v1 HMAC evidence", func(t *testing.T) {
		p := pool(t)
		server := rankingServer(t, p)
		base := topFloorService(t, p)
		driver, ok := base.Combat.(combat.Service)
		if !ok {
			t.Fatalf("topfloor combat service is %T", base.Combat)
		}
		actor, _, ref := topFloorPlayer(t, p, server)
		view, err := base.Load(ctx, actor, op())
		if err != nil {
			t.Fatal(err)
		}
		if err = base.SaveDefense(ctx, actor, []int64{ref.PartnerID}, 0, op()); err != nil {
			t.Fatal(err)
		}
		command := app.StartCommand{Formation: []int64{ref.PartnerID}, Enemy: view.Enemies[0].Occupant.TableID()}
		// A legacy attempt is one opened before TOP_FLOOR was client-capable.
		stalled := base
		stalled.Combat = stalledCombat{t0063UnflaggedCombat(t, base.Combat, d.ModeTopFloor)}
		if _, err = stalled.Start(ctx, actor, command, op()); err != nil {
			t.Fatalf("stalled legacy START: %v", err)
		}
		id, trust, policy := t0063AttemptRow(t, p, int64(actor.PlayerID), "TOP_FLOOR")
		if trust != d.TrustProfileID || policy != d.EntropyPolicyVersion {
			t.Fatalf("legacy attempt trust=%s policy=%s", trust, policy)
		}
		attemptID, err := ids.ParseUUID(id)
		if err != nil {
			t.Fatal(err)
		}
		attempt := t0066ReadAttempt(t, p, attemptID)
		report, err := os.ReadFile("../../../internal/domain/combat/replayschema/testdata/valid/top_floor_native.json")
		if err != nil {
			t.Fatal(err)
		}
		worker := &t0066CountingWorker{corpus: attempt.RulesCorpusID, report: report}
		resolving := driver
		resolving.Worker = worker
		resolved, err := resolving.Resolve(ctx, op(), attemptID)
		if err != nil {
			t.Fatal(err)
		}
		if worker.calls != 1 || resolved.Resolution.EvidenceVersion != d.ResolutionEvidenceV1 ||
			resolved.Resolution.StreamPolicy != d.EntropyPolicyVersion || resolved.Resolution.Producer != d.ProducerServerWorkerV1 ||
			resolved.Resolution.EngineABI != d.EngineABINone {
			t.Fatalf("legacy server resolution ran=%d %+v", worker.calls, resolved.Resolution)
		}
		hash, _, err := resolved.Resolution.CanonicalResolution(d.ResolutionEvidenceV1)
		if err != nil || hash != resolved.Attempt.ResolutionHash {
			t.Fatalf("legacy evidence hash %q stored %q err=%v", hash, resolved.Attempt.ResolutionHash, err)
		}
		stored, storedReport, err := store.ReadResolutionTx(ctx, p, resolved.Attempt.ResolutionHash)
		if err != nil || stored.EvidenceVersion != d.ResolutionEvidenceV1 || stored.StreamPolicy != d.EntropyPolicyVersion ||
			stored.Producer != d.ProducerServerWorkerV1 || !bytes.Equal(storedReport, report) {
			t.Fatalf("stored legacy resolution %+v report matches=%v err=%v", stored, bytes.Equal(storedReport, report), err)
		}
	})
}
