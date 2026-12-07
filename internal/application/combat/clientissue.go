package combat

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strconv"
	"time"

	d "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/clientbattle"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// Permanent-failure prefixes of CLIENT_BATTLE_DEFAULT_NO_SILENT_FALLBACK_V1
// rulings 4 and 5.
const (
	clientBattleFailedCode      = "CLIENT_BATTLE_FAILED"
	clientBattleUnavailableCode = "CLIENT_BATTLE_UNAVAILABLE"
)

// clientBattleFailure is one attempt fallback NONE closes permanently. Failure
// is the reason stored on the attempt row, so every later resolve answers with
// the same text.
type clientBattleFailure struct {
	AttemptID ids.UUID
	Failure   string
}

func (failure *clientBattleFailure) Error() string { return failure.permanentError().Error() }

func (failure *clientBattleFailure) permanentError() error {
	return fmt.Errorf("%w: %s", d.ErrResolverPermanent, failure.Failure)
}

// ClientBattleDecision is the explicit request-scope fact set a direct request
// entrypoint passes to ResolveForClientBattle (CLIENT_BATTLE_ROUTE_V3 ruling 3,
// lead ruling 2026-11-30). Constructing it is the decision: ResolveDetached and
// every reconciler keep calling Resolve and never build one, so no detached
// flight or background caller can issue. The header carriage travels with it
// only as a declaration; this type is what makes the call a request.
type ClientBattleDecision struct {
	Actor identity.ActorContext
	// Mode is the registered mode the entrypoint serves. The attempt must name
	// that registration's family; the job records the mode key.
	Mode    d.ModeKey
	Request clientbattle.Request
}

// RequestClientBattle builds the decision for one authenticated stock request.
// The header carriage is the edge's; the device key is the authenticated
// account id because the stock edge carries no device id (ruling 6, lead
// ruling 2026-11-30).
func RequestClientBattle(ctx context.Context, actor identity.ActorContext, mode d.ModeKey) ClientBattleDecision {
	carriage, _ := clientbattle.FromContext(ctx)
	carriage.DeviceID = clientBattleDeviceID(actor)
	return ClientBattleDecision{Actor: actor, Mode: mode, Request: carriage}
}

// clientBattleDeviceID is the ruling-6 device key: the authenticated account id
// (lead ruling 2026-11-30), because the stock edge carries no device id. The
// player id is only a defensive fallback for a context without an account.
func clientBattleDeviceID(actor identity.ActorContext) string {
	if !actor.AccountID.UUID().IsZero() {
		return actor.AccountID.UUID().String()
	}
	if actor.AccountUID.Valid() {
		return string(actor.AccountUID)
	}
	if actor.PlayerID.Valid() {
		return strconv.FormatInt(int64(actor.PlayerID), 10)
	}
	return ""
}

// deviceKey is the ruling-6 device identity: the authenticated account, never
// an unjudged carriage value a detached or foreign caller could set.
func (decision ClientBattleDecision) deviceKey() string {
	return clientBattleDeviceID(decision.Actor)
}

// originates reports the ruling-3 actor and frozen-gameplay-context equality.
func (decision ClientBattleDecision) originates(attempt d.Attempt) bool {
	if !decision.Actor.PlayerID.Valid() {
		return false
	}
	return attempt.ActorPlayer == int64(decision.Actor.PlayerID) && attempt.GameplayContextID == decision.Actor.ContextID.UUID().String()
}

// ResolveForClientBattle is Resolve for one authenticated stock request that
// may issue a client battle job (CLIENT_BATTLE_ROUTE_V3 ruling 3). Only direct
// request entrypoints call it; every other Resolve caller stays SERVER by
// construction.
func (s Service) ResolveForClientBattle(ctx context.Context, op operation.Context, attemptID ids.UUID, decision ClientBattleDecision) (Resolved, error) {
	return s.resolve(ctx, op, attemptID, &decision)
}

// issueClientJob runs the ruling-3 gate and, when every condition holds, inserts
// one ISSUED job in the same transaction as the attempt row lock. A nil deferral
// and nil failure mean the request must take the SERVER path (ineligible, an
// already terminal job, or a job it just expired). Under fallback NONE a
// refusing gate records the attempt's permanent failure in the same transaction
// and answers the typed failure (CLIENT_BATTLE_DEFAULT_NO_SILENT_FALLBACK_V1
// ruling 5).
func (s Service) issueClientJob(ctx context.Context, op operation.Context, attemptID ids.UUID, decision ClientBattleDecision) (*d.ClientBattleRequiredError, error) {
	var deferred *d.ClientBattleRequiredError
	var failure *clientBattleFailure
	_, err := s.Runner.Run(ctx, op, resolveProfile(), tx.Options{Isolation: tx.RepeatableRead}, tx.RetryPolicy{MaxAttempts: 3, RetryDefiniteAbort: true}, nil, func(ctx context.Context, scope tx.Scope) error {
		issued, failed, err := s.issueClientJobTx(ctx, scope.Tx, attemptID, decision, 0)
		if err != nil {
			return err
		}
		deferred, failure = issued, failed
		return nil
	})
	if err != nil {
		return nil, err
	}
	if failure != nil {
		return nil, failure.permanentError()
	}
	return deferred, nil
}

func (s Service) issueClientJobTx(ctx context.Context, t tx.Tx, attemptID ids.UUID, decision ClientBattleDecision, batchIndex int) (*d.ClientBattleRequiredError, *clientBattleFailure, error) {
	current, err := s.Store.LockAttemptTx(ctx, t, attemptID)
	if err != nil {
		return nil, nil, err
	}
	if current.State != d.Staged || !current.Runnable() {
		return nil, nil, nil
	}
	registration, registered := s.registration(decision.Mode)
	if !registered {
		s.refuseClientBattle(current, decision.Mode, "mode_mismatch")
		return nil, nil, nil
	}
	// Ruling 3 measures every deadline against one issue time read under the
	// attempt row lock.
	now, err := s.Store.NowTx(ctx, t)
	if err != nil {
		return nil, nil, err
	}
	tuning, err := s.routeTuningTx(ctx, t)
	if err != nil {
		return nil, nil, err
	}
	job, jobFound, err := s.Store.LockClientJobTx(ctx, t, current.ID)
	if err != nil {
		return nil, nil, err
	}
	// CLIENT_BATTLE_ROUTE_V3 ruling 4: an issued job follows its persisted
	// state; a later tuning change affects only new issues and never cancels or
	// re-gates the job the request already holds.
	if jobFound {
		if reason := clientBattleOriginates(current, registration, decision); reason != "" {
			return s.refuseOrFailClientBattleTx(ctx, t, current, decision.Mode, reason, tuning.Fallback)
		}
		return s.reissueClientJobTx(ctx, t, current, decision, job, now, tuning)
	}
	// CLIENT_BATTLE_DEFAULT_NO_SILENT_FALLBACK_V1 ruling 5: a new issue computes
	// the effective route first. SERVER is a choice, not a fallback, and no
	// check runs.
	samples := s.routeSamples(now, tuning)
	if d.EffectiveRouteFor(registration, tuning, decision.Mode, samples) != d.RouteClient {
		s.refuseClientBattle(current, decision.Mode, "route")
		return nil, nil, nil
	}
	if reason := clientBattleOriginates(current, registration, decision); reason != "" {
		return s.refuseOrFailClientBattleTx(ctx, t, current, decision.Mode, reason, tuning.Fallback)
	}
	return s.insertClientJobTx(ctx, t, current, registration, decision, now, tuning, batchIndex)
}

// clientBattleOriginates names the first refusal of ruling 3's actor and
// family conditions, or the empty string when both hold.
func clientBattleOriginates(current d.Attempt, registration d.ModeRegistration, decision ClientBattleDecision) string {
	if current.Locator.DomainKind != registration.Family {
		return "mode_mismatch"
	}
	if !decision.originates(current) {
		return "actor_or_context"
	}
	return ""
}

// insertClientJobTx is ruling 3's complete eligibility gate for an attempt that
// never had a job. A refusing check takes the SERVER path under fallback SERVER
// and records the permanent failure CLIENT_BATTLE_UNAVAILABLE:<reason> under
// fallback NONE (CLIENT_BATTLE_DEFAULT_NO_SILENT_FALLBACK_V1 ruling 5).
func (s Service) insertClientJobTx(ctx context.Context, t tx.Tx, current d.Attempt, registration d.ModeRegistration, decision ClientBattleDecision, now time.Time, tuning d.RouteTuning, batchIndex int) (*d.ClientBattleRequiredError, *clientBattleFailure, error) {
	engineABI, corpusID, ok := d.ParseBattleHeader(decision.Request.HeaderValues)
	if !ok {
		return s.refuseOrFailClientBattleTx(ctx, t, current, decision.Mode, "header", tuning.Fallback)
	}
	if !d.AcceptedClientEngineABI(engineABI) {
		return s.refuseOrFailClientBattleTx(ctx, t, current, decision.Mode, "engine_abi", tuning.Fallback)
	}
	if s.Rules == nil || current.RulesCorpusID != s.Rules.ID() || corpusID != s.Rules.ID() {
		return s.refuseOrFailClientBattleTx(ctx, t, current, decision.Mode, "corpus", tuning.Fallback)
	}
	snapshot, err := s.readSnapshotTx(ctx, t, current.SnapshotHash)
	if err != nil {
		return nil, nil, err
	}
	if snapshot.CorpusID != s.Rules.ID() {
		return s.refuseOrFailClientBattleTx(ctx, t, current, decision.Mode, "snapshot_corpus", tuning.Fallback)
	}
	// CLIENT_BATTLE_DEFAULT_NO_SILENT_FALLBACK_V1 ruling 6: the device cache
	// refuses only under fallback SERVER; under NONE it neither refuses nor
	// reroutes, so failures stay visible per attempt.
	if tuning.Fallback == d.RouteFallbackServer && s.Devices.Failing(decision.deviceKey()) {
		s.refuseClientBattle(current, decision.Mode, "device_failing")
		return nil, nil, nil
	}
	if snapshot.EntropyPolicy != d.ClientEntropyPolicyVersion {
		return s.refuseOrFailClientBattleTx(ctx, t, current, decision.Mode, "stream_policy", tuning.Fallback)
	}
	if current.TrustProfile != registration.NewAttemptTrust() {
		return s.refuseOrFailClientBattleTx(ctx, t, current, decision.Mode, "trust", tuning.Fallback)
	}
	if current.ResultDeadline.Sub(now) < d.ClientJobWindow(tuning.JobDeadlineSeconds) {
		return s.refuseOrFailClientBattleTx(ctx, t, current, decision.Mode, "deadline", tuning.Fallback)
	}
	if s.Prepare == nil {
		return s.refuseOrFailClientBattleTx(ctx, t, current, decision.Mode, "preparer", tuning.Fallback)
	}
	prepared, err := s.Prepare.PrepareInput(snapshot)
	if err != nil {
		return s.refuseOrFailClientBattleTx(ctx, t, current, decision.Mode, "prepared_input", tuning.Fallback)
	}
	seed, err := s.clientSeed(current)
	if err != nil {
		return nil, nil, err
	}
	job := d.ClientJob{
		AttemptID:         current.ID,
		Mode:              string(decision.Mode),
		EngineABI:         engineABI,
		CorpusID:          s.Rules.ID(),
		TransformID:       prepared.TransformID,
		SnapshotHash:      current.SnapshotHash,
		PreparedInputHash: prepared.Hash,
		StreamPolicy:      d.ClientEntropyPolicyVersion,
		Seed:              seed,
		IssuedAt:          now.UTC(),
		Deadline:          clientJobDeadline(now, tuning, current.ResultDeadline, batchIndex),
		State:             d.ClientJobIssued,
		DeviceID:          decision.deviceKey(),
	}
	if err = job.Validate(); err != nil {
		return s.refuseOrFailClientBattleTx(ctx, t, current, decision.Mode, "job", tuning.Fallback)
	}
	if err = s.Store.InsertClientJobTx(ctx, t, job); err != nil {
		return nil, nil, err
	}
	logClientBattle("issue", job, d.ProducerClientEngineV1, "", 0)
	return clientBattleDeferral(job, prepared.Canonical), nil, nil
}

// clientJobDeadline spreads one wave's jobs so a client that plays them
// serially keeps each job's window. A single job (batchIndex 0) keeps the flat
// deadline; later waves add at most fifteen seconds each and never pass the
// attempt's result deadline.
func clientJobDeadline(now time.Time, tuning d.RouteTuning, resultDeadline time.Time, batchIndex int) time.Time {
	window := time.Duration(tuning.JobDeadlineSeconds) * time.Second
	step := min(window, 15*time.Second)
	deadline := now.Add(window + time.Duration(batchIndex)*step)
	if deadline.After(resultDeadline) {
		deadline = resultDeadline
	}
	return deadline.UTC()
}

// reissueClientJobTx answers an attempt that already holds a job. An unexpired
// ISSUED job of the same engine, header and pinned input is re-delivered with
// no second row. A job the server no longer serves, or one past its deadline,
// is expired with the fallback the tuning names in this transaction; everything
// else falls through to today's server path (which waits on an ISSUED job and
// runs the worker after a SERVER expiry).
func (s Service) reissueClientJobTx(ctx context.Context, t tx.Tx, current d.Attempt, decision ClientBattleDecision, job d.ClientJob, now time.Time, tuning d.RouteTuning) (*d.ClientBattleRequiredError, *clientBattleFailure, error) {
	switch job.State {
	case d.ClientJobUploaded, d.ClientJobDeclined, d.ClientJobExpired:
		return nil, nil, nil
	case d.ClientJobIssued:
	default:
		return nil, nil, d.ErrIntegrity
	}
	if !s.clientJobServed(current, job) {
		return nil, nil, s.expireJobTx(ctx, t, current.ID, job, "not_served", tuning.Fallback)
	}
	if !now.Before(job.Deadline) {
		return nil, nil, s.expireJobTx(ctx, t, current.ID, job, "deadline", tuning.Fallback)
	}
	engineABI, corpusID, ok := d.ParseBattleHeader(decision.Request.HeaderValues)
	if !ok || engineABI != job.EngineABI || corpusID != job.CorpusID || job.DeviceID != decision.deviceKey() {
		if tuning.Fallback == d.RouteFallbackServer {
			s.refuseClientBattle(current, decision.Mode, "job_identity")
			return nil, nil, nil
		}
		if err := s.expireJobTx(ctx, t, current.ID, job, "job_identity", tuning.Fallback); err != nil {
			return nil, nil, err
		}
		return s.refuseOrFailClientBattleTx(ctx, t, current, decision.Mode, "job_identity", tuning.Fallback)
	}
	snapshot, err := s.readSnapshotTx(ctx, t, current.SnapshotHash)
	if err != nil {
		return nil, nil, err
	}
	prepared, err := s.Prepare.PrepareInput(snapshot)
	if err != nil {
		return nil, nil, s.expireJobTx(ctx, t, current.ID, job, "prepared_input", tuning.Fallback)
	}
	if prepared.Hash != job.PreparedInputHash || prepared.TransformID != job.TransformID {
		return nil, nil, s.expireJobTx(ctx, t, current.ID, job, "identity_changed", tuning.Fallback)
	}
	logClientBattle("redeliver", job, d.ProducerClientEngineV1, "", 0)
	return clientBattleDeferral(job, prepared.Canonical), nil, nil
}

// refuseOrFailClientBattleTx applies CLIENT_BATTLE_DEFAULT_NO_SILENT_FALLBACK_V1
// ruling 5 to one refusing eligibility check: fallback SERVER keeps today's
// named refusal and SERVER path; fallback NONE records the attempt's permanent
// CLIENT_BATTLE_UNAVAILABLE:<reason> failure in this transaction.
func (s Service) refuseOrFailClientBattleTx(ctx context.Context, t tx.Tx, current d.Attempt, mode d.ModeKey, reason string, fallback d.RouteFallback) (*d.ClientBattleRequiredError, *clientBattleFailure, error) {
	if fallback == d.RouteFallbackServer {
		s.refuseClientBattle(current, mode, reason)
		return nil, nil, nil
	}
	failure, err := s.failClientBattleTx(ctx, t, current, mode, clientBattleUnavailableCode, reason)
	if err != nil {
		return nil, nil, err
	}
	return nil, failure, nil
}

// failClientBattleTx records one permanent resolver failure on the attempt row
// the caller already holds locked, and writes the ruling-9 event=failure line.
func (s Service) failClientBattleTx(ctx context.Context, t tx.Tx, current d.Attempt, mode d.ModeKey, code, reason string) (*clientBattleFailure, error) {
	stored := code + ":" + reason
	if len(stored) > 512 {
		stored = stored[:512]
	}
	next, err := current.FailResolution(true, stored)
	if err != nil {
		return nil, err
	}
	if err = s.Store.SaveAttemptTx(ctx, t, next, current.StateVersion); err != nil {
		return nil, err
	}
	logClientBattle("failure", d.ClientJob{AttemptID: current.ID, Mode: string(mode)}, d.ProducerServerWorkerV1, reason, 0)
	return &clientBattleFailure{AttemptID: current.ID, Failure: stored}, nil
}

// clientJobServed reports ruling 7's redeploy rule: the engine ABI, corpus,
// stream policy, snapshot binding and input builder the job was issued under
// must all still be served.
func (s Service) clientJobServed(current d.Attempt, job d.ClientJob) bool {
	return d.AcceptedClientEngineABI(job.EngineABI) && job.StreamPolicy == d.ClientEntropyPolicyVersion &&
		s.Rules != nil && job.CorpusID == s.Rules.ID() && job.SnapshotHash == current.SnapshotHash && s.Prepare != nil
}

func clientBattleDeferral(job d.ClientJob, prepared json.RawMessage) *d.ClientBattleRequiredError {
	inputs := make([]json.RawMessage, 1)
	if prepared != nil {
		inputs[0] = append(json.RawMessage(nil), prepared...)
	}
	return &d.ClientBattleRequiredError{Jobs: []d.ClientJob{job}, PreparedInputs: inputs}
}

// clientSeed takes the six words the job pins from the frozen MRG stream
// (ruling 13): H = HMAC-SHA256(EntropyRoot(attempt), domain).
func (s Service) clientSeed(current d.Attempt) ([6]uint32, error) {
	key, err := s.Keys.Key(current.EntropyKeyVersion)
	if err != nil {
		return [6]uint32{}, fmt.Errorf("%w: %v", d.ErrKeyUnavailable, err)
	}
	root, err := d.EntropyRoot(key, current.ID, current.SnapshotHash)
	if err != nil {
		return [6]uint32{}, err
	}
	return d.ClientSeed(root), nil
}

func (s Service) readSnapshotTx(ctx context.Context, q tx.Queryer, hash string) (d.Snapshot, error) {
	raw, err := s.Store.ReadSnapshotTx(ctx, q, hash)
	if err != nil {
		return d.Snapshot{}, err
	}
	return d.DecodeSnapshot(raw, hash)
}

// routeTuningTx reads the combat_route_tuning document in the issue
// transaction; a missing overlay is the explicit factory document. A stored
// version-1 document without "fallback" reads as NONE (ruling 2).
func (s Service) routeTuningTx(ctx context.Context, q tx.Queryer) (d.RouteTuning, error) {
	if s.Routes == nil {
		return d.DefaultRouteTuning(), nil
	}
	row, found, err := s.Routes.RouteTuningCurrentTx(ctx, q, false)
	if err != nil {
		return d.RouteTuning{}, err
	}
	if !found {
		return d.DefaultRouteTuning(), nil
	}
	d.NormalizeRouteTuning(&row.Tuning)
	return row.Tuning, nil
}

func (s Service) routeSamples(now time.Time, tuning d.RouteTuning) d.RouteSampleSnapshot {
	if s.Samples == nil {
		return d.RouteSampleSnapshot{Now: now}
	}
	return s.Samples.Snapshot(now, time.Duration(tuning.Auto.SaturatedWindowSeconds)*time.Second)
}

// attemptModeLabel is the mode family the attempt was frozen under; it labels
// one log line when the exact mode key is no longer in scope.
func attemptModeLabel(attempt d.Attempt) d.ModeKey {
	return d.ModeKey(attempt.Locator.DomainKind)
}

// logClientBattle writes ruling 12's one structured line. It never carries a
// snapshot, report body or header value.
func logClientBattle(event string, job d.ClientJob, producer, reason string, duration time.Duration) {
	log.Printf("combat client battle event=%s attempt=%s mode=%s producer=%s reason=%s duration_ms=%d",
		event, job.AttemptID, job.Mode, producer, reason, duration.Milliseconds())
}

func (s Service) refuseClientBattle(attempt d.Attempt, mode d.ModeKey, reason string) {
	log.Printf("combat client battle event=refusal attempt=%s mode=%s producer=SERVER_WORKER_V1 reason=%s duration_ms=0",
		attempt.ID, mode, reason)
}
