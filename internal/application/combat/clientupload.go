package combat

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"
	"unicode"
	"unicode/utf8"

	d "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/domain/combat/replayschema"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// CLIENT_BATTLE_ROUTE_V3 ruling 5, the winner fence: one client battle result
// per attempt. The four refusals are typed so the later MID 9901 wire leaf can
// map them to 403, 409 and 400 without inspecting a message.
var (
	// ErrClientBattleForbidden is a foreign or unauthenticated upload; the
	// attempt and its job are unchanged.
	ErrClientBattleForbidden = errors.New("combat: client battle upload is not the attempt's actor")
	// ErrClientBattleConflict is an upload the server's stored decision already
	// answered differently; nothing is flipped.
	ErrClientBattleConflict = errors.New("combat: client battle upload conflicts with the stored decision")
	// ErrClientBattleExpired is an upload after the job deadline or against a
	// server-derived resolution; the attempt falls back to SERVER.
	ErrClientBattleExpired = errors.New("combat: client battle job expired")
	// ErrClientBattleInvalid is a structurally invalid upload; its job falls
	// back to SERVER.
	ErrClientBattleInvalid = errors.New("combat: client battle upload is invalid")
)

// ClientUploadState is the MID 9901 acknowledgement: a new decision was
// stored, the stored decision already matched this upload, or a client decline
// was recorded (CLIENT_BATTLE_DELIVERY_V1 rule 3).
type ClientUploadState string

const (
	ClientUploadStored        ClientUploadState = "STORED"
	ClientUploadIdempotent    ClientUploadState = "IDEMPOTENT"
	ClientUploadStateDeclined ClientUploadState = "DECLINED"
)

// ClientUploadResult is the wire tagged union's discriminant (ruling 14).
type ClientUploadResult string

const (
	ClientUploadUploaded ClientUploadResult = "UPLOADED"
	ClientUploadDeclined ClientUploadResult = "DECLINED"
)

const maxClientUploadCounter = 1<<31 - 1

// ClientUpload is MID 9901's already-decoded request: the common fields plus
// either the UPLOADED result (outcome, report bytes, draws, reseeds) or the
// DECLINED result (its registered decline reason). Hashes, provenance and
// frozen bindings are always built by the server, never taken from here.
type ClientUpload struct {
	AttemptID ids.UUID
	EngineABI string
	CorpusID  string
	EngineMS  int64
	// WallMS and SetupMS are the V6 timing telemetry the phone sends beside
	// engine_ms. Zero is also the value an older runner omits, so a bench shows
	// no sample rather than inventing a wall time.
	WallMS  int64
	SetupMS int64
	Result  ClientUploadResult
	// Outcome, Report, Draws and Reseeds belong only to UPLOADED.
	Outcome d.Outcome
	Report  []byte
	Draws   uint64
	Reseeds uint64
	// DeclineReason belongs only to DECLINED.
	DeclineReason d.DeclineReason
	// DeclineDetail is the optional bounded diagnostic text a DECLINED upload
	// carries; it never affects the resolution identity.
	DeclineDetail string
}

// maxDeclineDetailBytes bounds the operator-visible decline diagnostic.
const maxDeclineDetailBytes = 256

// validDeclineDetail accepts readable UTF-8 text without C0, DEL, or C1 control characters.
func validDeclineDetail(value string) bool {
	if len(value) > maxDeclineDetailBytes || !utf8.ValidString(value) {
		return false
	}
	for _, character := range value {
		if unicode.IsControl(character) {
			return false
		}
	}
	return true
}

// Validate refuses a decoded upload the fenced transaction must not consider:
// the tagged fields are mutually exclusive and every integer is in ruling 14's
// range. The replay report's own schema and budget are checked later, under
// the attempt lock, because an invalid report falls back instead of vanishing.
func (u ClientUpload) Validate() error {
	if u.AttemptID.IsZero() {
		return clientBattleInvalid("attempt_id is zero")
	}
	if u.EngineMS < 0 || u.EngineMS > d.MaxClientJobEngineMS {
		return clientBattleInvalid("engine_ms is outside the accepted range")
	}
	if u.WallMS < 0 || u.WallMS > d.MaxClientJobEngineMS {
		return clientBattleInvalid("wall_ms is outside the accepted range")
	}
	if u.SetupMS < 0 || u.SetupMS > d.MaxClientJobEngineMS {
		return clientBattleInvalid("setup_ms is outside the accepted range")
	}
	if len(u.CorpusID) != 64 {
		return clientBattleInvalid("corpus_id is not 64 characters")
	}
	if u.Outcome.Frames < 0 || u.Outcome.Frames > maxClientUploadCounter {
		return clientBattleInvalid("outcome.frames is outside the accepted range")
	}
	if u.Draws > maxClientUploadCounter {
		return clientBattleInvalid("draws is outside the accepted range")
	}
	if u.Reseeds > maxClientUploadCounter {
		return clientBattleInvalid("reseeds is outside the accepted range")
	}
	if u.DeclineDetail != "" && !validDeclineDetail(u.DeclineDetail) {
		return clientBattleInvalid("decline_detail is not bounded readable text")
	}
	switch u.Result {
	case ClientUploadUploaded:
		if u.Outcome.Star < 0 || u.Outcome.Star > 3 {
			return clientBattleInvalid("outcome.star is outside 0..3")
		}
		if u.DeclineReason != "" {
			return clientBattleInvalid("UPLOADED result carries decline_reason")
		}
		if u.DeclineDetail != "" {
			return clientBattleInvalid("UPLOADED result carries decline_detail")
		}
		return nil
	case ClientUploadDeclined:
		empty := u.DeclineReason.Valid() && len(u.Report) == 0 && u.Outcome == (d.Outcome{}) && u.Draws == 0 && u.Reseeds == 0
		if !empty {
			return clientBattleInvalid("DECLINED result has an invalid reason or uploaded fields")
		}
		return nil
	default:
		return clientBattleInvalid("result is not UPLOADED or DECLINED")
	}
}

func clientBattleInvalid(reason string) error {
	return fmt.Errorf("%w: %s", ErrClientBattleInvalid, reason)
}

// UploadClientResult decides one client battle result under the attempt's row
// lock in ruling 5's order. A refusal that records a durable fallback commits
// that fallback and still returns its error; an internal failure rolls the
// whole transaction back. The returned state is STORED for a new resolution or
// a recorded decline, and IDEMPOTENT for the same complete identity replayed.
func (s Service) UploadClientResult(ctx context.Context, actor identity.ActorContext, gameplayContextID ids.UUID, upload ClientUpload) (ClientUploadState, error) {
	if !actor.PlayerID.Valid() || gameplayContextID.IsZero() {
		return "", fmt.Errorf("client battle upload actor or gameplay context is invalid: %w", ErrClientBattleForbidden)
	}
	if err := upload.Validate(); err != nil {
		// CLIENT_BATTLE_DEFAULT_NO_SILENT_FALLBACK_V1 ruling 7: a Validate
		// refusal that names the actor's own attempt declines its issued job at
		// once. The reply keeps T0115's named check.
		if declineErr := s.DeclineRefusedUpload(ctx, actor, upload.AttemptID); declineErr != nil {
			log.Printf("combat client battle event=refusal stage=validate_decline cause=%q", declineErr)
		}
		return "", err
	}
	// A delivery-bench attempt is acknowledged from the process-local run store
	// and never reaches a combat row, so no reward, progress or route sample can
	// follow it (T0137; owner request 2026-12-08).
	if state, handled, benchErr := s.Bench.RecordDelivery(actor.AccountID.UUID().String(), int64(actor.PlayerID), gameplayContextID.String(), upload, time.Now().UTC()); handled {
		return state, benchErr
	}
	var decision uploadDecision
	_, err := s.Runner.Run(ctx, operation.Context{}, resolveProfile(), tx.Options{Isolation: tx.RepeatableRead}, tx.RetryPolicy{MaxAttempts: 3, RetryDefiniteAbort: true}, nil, func(transactionContext context.Context, scope tx.Scope) error {
		decided, err := s.uploadTx(transactionContext, scope.Tx, actor, gameplayContextID, upload)
		if err != nil {
			return err
		}
		decision = decided
		return nil
	})
	if err != nil {
		return "", err
	}
	return decision.state, decision.refusal
}

// uploadDecision is one committed fence outcome: either a state and no error,
// or the typed refusal the caller answers. Returning it from the transaction
// body as nil commits any fallback the refusal recorded.
type uploadDecision struct {
	state   ClientUploadState
	refusal error
}

func (s Service) uploadTx(ctx context.Context, t tx.Tx, actor identity.ActorContext, gameplayContextID ids.UUID, upload ClientUpload) (uploadDecision, error) {
	current, err := s.Store.LockAttemptTx(ctx, t, upload.AttemptID)
	if errors.Is(err, ErrAttemptNotFound) {
		return uploadDecision{refusal: fmt.Errorf("client battle attempt was not found: %w", ErrClientBattleForbidden)}, nil
	}
	if err != nil {
		return uploadDecision{}, err
	}
	if current.ActorPlayer != int64(actor.PlayerID) || current.GameplayContextID != gameplayContextID.String() {
		logClientBattle("refusal", d.ClientJob{AttemptID: current.ID, Mode: string(attemptModeLabel(current))}, d.ProducerClientEngineV1, "forbidden", 0)
		return uploadDecision{refusal: fmt.Errorf("client battle actor or gameplay context does not match the attempt: %w", ErrClientBattleForbidden)}, nil
	}
	if current.State == d.Terminal && current.ResolutionHash == "" {
		logClientBattle("refusal", d.ClientJob{AttemptID: current.ID, Mode: string(attemptModeLabel(current))}, d.ProducerClientEngineV1, "terminal", 0)
		return uploadDecision{refusal: fmt.Errorf("client battle attempt is terminal without a resolution: %w", ErrClientBattleConflict)}, nil
	}
	job, jobFound, err := s.Store.LockClientJobTx(ctx, t, current.ID)
	if err != nil {
		return uploadDecision{}, err
	}
	if current.ResolutionHash != "" {
		return s.storedResolutionTx(ctx, t, current, job, jobFound, upload)
	}
	if current.State != d.Staged || !current.Runnable() {
		logClientBattle("refusal", d.ClientJob{AttemptID: current.ID, Mode: string(attemptModeLabel(current))}, d.ProducerClientEngineV1, "not_runnable", 0)
		return uploadDecision{refusal: fmt.Errorf("client battle attempt is not staged and runnable: %w", ErrClientBattleConflict)}, nil
	}
	if !jobFound {
		logClientBattle("refusal", d.ClientJob{AttemptID: current.ID, Mode: string(attemptModeLabel(current))}, d.ProducerClientEngineV1, "no_job", 0)
		return uploadDecision{refusal: fmt.Errorf("client battle attempt has no job: %w", ErrClientBattleInvalid)}, nil
	}
	switch job.State {
	case d.ClientJobExpired:
		logClientBattle("refusal", job, d.ProducerClientEngineV1, "expired", 0)
		return uploadDecision{refusal: fmt.Errorf("client battle job is expired: %w", ErrClientBattleExpired)}, nil
	case d.ClientJobDeclined:
		// CLIENT_BATTLE_DELIVERY_V1 rule 4: the same client decline answers
		// DECLINED again instead of a conflict.
		if upload.Result == ClientUploadDeclined {
			return uploadDecision{state: ClientUploadStateDeclined}, nil
		}
		logClientBattle("refusal", job, d.ProducerClientEngineV1, "conflict", 0)
		return uploadDecision{refusal: fmt.Errorf("client battle job is already declined: %w", ErrClientBattleConflict)}, nil
	case d.ClientJobUploaded:
		logClientBattle("refusal", job, d.ProducerClientEngineV1, "conflict", 0)
		return uploadDecision{refusal: fmt.Errorf("client battle job is already uploaded: %w", ErrClientBattleConflict)}, nil
	case d.ClientJobIssued:
	default:
		return uploadDecision{}, d.ErrIntegrity
	}
	if job.CorpusID != current.RulesCorpusID || job.SnapshotHash != current.SnapshotHash {
		return uploadDecision{}, d.ErrIntegrity
	}
	if upload.EngineABI != job.EngineABI || upload.CorpusID != job.CorpusID {
		return s.invalidUploadTx(ctx, t, current.ID, job, upload.EngineMS, "engine_abi or corpus_id does not match the issued job")
	}
	now, err := s.Store.NowTx(ctx, t)
	if err != nil {
		return uploadDecision{}, err
	}
	if !now.Before(job.Deadline) {
		fallback, err := s.tuningFallbackTx(ctx, t)
		if err != nil {
			return uploadDecision{}, err
		}
		if err = s.expireJobTx(ctx, t, current.ID, job, "deadline", fallback); err != nil {
			return uploadDecision{}, err
		}
		return uploadDecision{refusal: fmt.Errorf("client battle job deadline has passed: %w", ErrClientBattleExpired)}, nil
	}
	if upload.Result == ClientUploadDeclined {
		if upload.DeclineDetail != "" {
			log.Printf("combat client battle event=decline_detail attempt_id=%s reason=%s detail=%q", current.ID, upload.DeclineReason, upload.DeclineDetail)
		}
		if err = s.declineJobTx(ctx, t, current.ID, job, upload.EngineMS, upload.DeclineReason); err != nil {
			return uploadDecision{}, err
		}
		return uploadDecision{state: ClientUploadStateDeclined}, nil
	}
	if err = replayschema.Validate(upload.Report); err != nil {
		var schemaError *replayschema.Error
		if errors.As(err, &schemaError) {
			err = fmt.Errorf("report schema rejected at %s (rule %s)", schemaError.Path, schemaError.Rule)
		} else {
			err = errors.New("report schema rejected")
		}
		return s.invalidUploadTx(ctx, t, current.ID, job, upload.EngineMS, err.Error())
	}
	resolution := clientResolution(current, job.EngineABI, upload)
	if err = resolution.Validate(current, upload.Report); err != nil {
		return uploadDecision{}, err
	}
	hash, _, err := resolution.CanonicalResolution(d.ResolutionEvidenceV2)
	if err != nil {
		return uploadDecision{}, err
	}
	next, err := current.Resolve(hash)
	if err != nil {
		return uploadDecision{}, err
	}
	if err = s.Store.InsertResolutionTx(ctx, t, hash, resolution, upload.Report); err != nil {
		return uploadDecision{}, err
	}
	engineMS := upload.EngineMS
	transition := d.ClientJobTransition{From: d.ClientJobIssued, To: d.ClientJobUploaded, EngineMS: &engineMS}
	if err = s.Store.TransitionClientJobTx(ctx, t, current.ID, transition); err != nil {
		return uploadDecision{}, err
	}
	s.Devices.Observe(job.DeviceID, d.ClientJobUploaded)
	logClientBattle("upload", job, d.ProducerClientEngineV1, "", time.Duration(upload.EngineMS)*time.Millisecond)
	if err = s.Store.SaveAttemptTx(ctx, t, next, current.StateVersion); err != nil {
		return uploadDecision{}, err
	}
	return uploadDecision{state: ClientUploadStored}, nil
}

// storedResolutionTx answers an upload for an attempt that already holds a
// resolution. The complete version-2 identity (outcome, canonical report,
// draws, reseeds, producer, stream policy and engine ABI) decides idempotency;
// a server-derived resolution always wins as expired and nothing is flipped.
func (s Service) storedResolutionTx(ctx context.Context, t tx.Tx, attempt d.Attempt, job d.ClientJob, jobFound bool, upload ClientUpload) (uploadDecision, error) {
	stored, _, err := s.Store.ReadResolutionTx(ctx, t, attempt.ResolutionHash)
	if err != nil {
		return uploadDecision{}, err
	}
	if stored.Producer == d.ProducerServerWorkerV1 {
		logClientBattle("refusal", d.ClientJob{AttemptID: attempt.ID, Mode: string(attemptModeLabel(attempt))}, d.ProducerServerWorkerV1, "server_resolution", 0)
		return uploadDecision{refusal: fmt.Errorf("client battle attempt already has a server resolution: %w", ErrClientBattleExpired)}, nil
	}
	if upload.Result != ClientUploadUploaded || !jobFound || upload.EngineABI != job.EngineABI {
		logClientBattle("refusal", d.ClientJob{AttemptID: attempt.ID, Mode: string(attemptModeLabel(attempt))}, d.ProducerClientEngineV1, "conflict", 0)
		return uploadDecision{refusal: fmt.Errorf("client battle upload does not match the stored result: %w", ErrClientBattleConflict)}, nil
	}
	candidate := clientResolution(attempt, job.EngineABI, upload)
	candidateHash, _, err := candidate.CanonicalResolution(d.ResolutionEvidenceV2)
	if err != nil {
		return uploadDecision{}, err
	}
	if candidateHash == attempt.ResolutionHash {
		return uploadDecision{state: ClientUploadIdempotent}, nil
	}
	logClientBattle("refusal", d.ClientJob{AttemptID: attempt.ID, Mode: string(attemptModeLabel(attempt))}, d.ProducerClientEngineV1, "conflict", 0)
	return uploadDecision{refusal: fmt.Errorf("client battle upload identity differs from the stored result: %w", ErrClientBattleConflict)}, nil
}

// invalidUploadDecline is the registered decline reason recorded when the
// server rejects an UPLOADED report or a capability mismatch: the client run
// produced no usable result. Ruling 11's enum has no server-invalid value.
const invalidUploadDecline = d.DeclineRuntimeError

func (s Service) invalidUploadTx(ctx context.Context, t tx.Tx, attempt ids.UUID, job d.ClientJob, engineMS int64, reason string) (uploadDecision, error) {
	if err := s.declineJobTx(ctx, t, attempt, job, engineMS, invalidUploadDecline); err != nil {
		return uploadDecision{}, err
	}
	return uploadDecision{refusal: clientBattleInvalid(reason)}, nil
}

// declineJobTx records a client decline and the irreversible fallback the
// tuning names in this transaction (CLIENT_BATTLE_DEFAULT_NO_SILENT_FALLBACK_V1
// rulings 3 and 9), then feeds the ruling-6 device streak only under a SERVER
// fallback.
func (s Service) declineJobTx(ctx context.Context, t tx.Tx, attempt ids.UUID, job d.ClientJob, engineMS int64, reason d.DeclineReason) error {
	fallback, err := s.tuningFallbackTx(ctx, t)
	if err != nil {
		return err
	}
	ms := engineMS
	transition := d.ClientJobTransition{From: d.ClientJobIssued, To: d.ClientJobDeclined, Fallback: string(fallback), DeclineReason: reason, EngineMS: &ms}
	if err = s.Store.TransitionClientJobTx(ctx, t, attempt, transition); err != nil {
		return err
	}
	logClientBattle("decline", job, d.ProducerClientEngineV1, string(reason), time.Duration(engineMS)*time.Millisecond)
	s.observeFallback(job.DeviceID, d.ClientJobDeclined, fallback, job, "declined", time.Duration(engineMS)*time.Millisecond)
	return nil
}

// expireJobTx records a deadline or unserved-job expiry with the fallback the
// tuning names in this transaction (CLIENT_BATTLE_DEFAULT_NO_SILENT_FALLBACK_V1
// rulings 3 and 9), then feeds the ruling-6 device streak only under a SERVER
// fallback.
func (s Service) expireJobTx(ctx context.Context, t tx.Tx, attempt ids.UUID, job d.ClientJob, reason string, fallback d.RouteFallback) error {
	transition := d.ClientJobTransition{From: d.ClientJobIssued, To: d.ClientJobExpired, Fallback: string(fallback), ExpiryReason: reason}
	if err := s.Store.TransitionClientJobTx(ctx, t, attempt, transition); err != nil {
		return err
	}
	logClientBattle("expiry", job, d.ProducerClientEngineV1, reason, 0)
	s.observeFallback(job.DeviceID, d.ClientJobExpired, fallback, job, reason, 0)
	return nil
}

// observeFallback writes ruling 9's fallback (SERVER) or failure (NONE) line
// and feeds the ruling-6 cache only while a SERVER fallback is configured.
func (s Service) observeFallback(deviceID string, state d.ClientJobState, fallback d.RouteFallback, job d.ClientJob, reason string, duration time.Duration) {
	if fallback == d.RouteFallbackServer {
		s.Devices.Observe(deviceID, state)
		logClientBattle("fallback", job, d.ProducerServerWorkerV1, reason, duration)
		return
	}
	logClientBattle("failure", job, d.ProducerServerWorkerV1, reason, duration)
}

// tuningFallbackTx reads the tuning's fallback in the caller's transaction; a
// missing overlay is the factory NONE.
func (s Service) tuningFallbackTx(ctx context.Context, q tx.Queryer) (d.RouteFallback, error) {
	tuning, err := s.routeTuningTx(ctx, q)
	if err != nil {
		return "", err
	}
	if !tuning.Fallback.Valid() {
		return "", d.ErrIntegrity
	}
	return tuning.Fallback, nil
}

// clientResolution builds the server-owned evidence of one client upload. The
// engine ABI comes from the issued job; every other frozen binding comes from
// the attempt.
func clientResolution(attempt d.Attempt, engineABI string, upload ClientUpload) d.Resolution {
	return d.Resolution{
		AttemptID:       attempt.ID.String(),
		SnapshotHash:    attempt.SnapshotHash,
		RulesCorpusID:   attempt.RulesCorpusID,
		Outcome:         upload.Outcome,
		ReportSHA256:    d.ReportHash(upload.Report),
		ReportBytes:     int64(len(upload.Report)),
		ReportEncoding:  d.ReportEncoding,
		EntropyDraws:    upload.Draws,
		EntropyReseeds:  upload.Reseeds,
		EvidenceVersion: d.ResolutionEvidenceV2,
		Producer:        d.ProducerClientEngineV1,
		StreamPolicy:    d.ClientEntropyPolicyVersion,
		EngineABI:       engineABI,
	}
}

// clientJobDecision classifies an attempt's persisted job decision before a
// worker is dispatched (CLIENT_BATTLE_ROUTE_V3 ruling 5 step 5,
// CLIENT_BATTLE_DEFAULT_NO_SILENT_FALLBACK_V1 ruling 4). An unexpired ISSUED
// job or an UPLOADED one means the client owns the result, so the server caller
// waits. A job past its deadline is expired here, before any worker runs, with
// the tuning's fallback read in this transaction. A DECLINED or EXPIRED job
// with fallback NONE names the permanent failure reason; with SERVER it runs
// the worker.
func (s Service) clientJobDecision(ctx context.Context, op operation.Context, attempt ids.UUID) (clientJobDecision, error) {
	var decision clientJobDecision
	_, err := s.Runner.Run(ctx, op, resolveProfile(), tx.Options{Isolation: tx.RepeatableRead}, tx.RetryPolicy{MaxAttempts: 3, RetryDefiniteAbort: true}, nil, func(ctx context.Context, scope tx.Scope) error {
		job, found, err := s.Store.LockClientJobTx(ctx, scope.Tx, attempt)
		if err != nil || !found {
			return err
		}
		switch job.State {
		case d.ClientJobUploaded:
			decision.Busy = true
		case d.ClientJobDeclined:
			if job.Fallback == d.ClientBattleFallbackNone {
				decision.FailureReason = string(job.DeclineReason)
			}
		case d.ClientJobExpired:
			if job.Fallback == d.ClientBattleFallbackNone {
				decision.FailureReason = job.ExpiryReason
				if decision.FailureReason == "" {
					decision.FailureReason = "expired"
				}
			}
		case d.ClientJobIssued:
			now, err := s.Store.NowTx(ctx, scope.Tx)
			if err != nil {
				return err
			}
			if now.Before(job.Deadline) {
				decision.Busy = true
				return nil
			}
			fallback, err := s.tuningFallbackTx(ctx, scope.Tx)
			if err != nil {
				return err
			}
			if err = s.expireJobTx(ctx, scope.Tx, attempt, job, "deadline", fallback); err != nil {
				return err
			}
			if fallback == d.RouteFallbackNone {
				decision.FailureReason = "deadline"
			}
		default:
			return d.ErrIntegrity
		}
		return nil
	})
	return decision, err
}

// clientJobDecision is the pre-dispatch answer: the server waits (Busy), runs
// the worker, or fails the attempt permanently with FailureReason.
type clientJobDecision struct {
	Busy          bool
	FailureReason string
}

// serverFallbackTx is the worker insert's re-check under the attempt row lock
// (ruling 5 step 5). It refuses to insert while the job is ISSUED and before
// its deadline; at the deadline the first caller expires it with the tuning's
// fallback. When that fallback is NONE it answers the failure reason so the
// caller can roll the insert back, record the permanent failure and return
// ErrResolverPermanent (CLIENT_BATTLE_DEFAULT_NO_SILENT_FALLBACK_V1 ruling 4).
func (s Service) serverFallbackTx(ctx context.Context, t tx.Tx, attempt ids.UUID) (string, error) {
	job, found, err := s.Store.LockClientJobTx(ctx, t, attempt)
	if err != nil || !found {
		return "", err
	}
	switch job.State {
	case d.ClientJobIssued:
		now, err := s.Store.NowTx(ctx, t)
		if err != nil {
			return "", err
		}
		if now.Before(job.Deadline) {
			return "", d.ErrNotReady
		}
		fallback, err := s.tuningFallbackTx(ctx, t)
		if err != nil {
			return "", err
		}
		if err = s.expireJobTx(ctx, t, attempt, job, "deadline", fallback); err != nil {
			return "", err
		}
		if fallback == d.RouteFallbackNone {
			return "deadline", nil
		}
		return "", nil
	case d.ClientJobDeclined:
		if job.Fallback == d.ClientBattleFallbackNone {
			return string(job.DeclineReason), nil
		}
		return "", nil
	case d.ClientJobExpired:
		if job.Fallback == d.ClientBattleFallbackNone {
			if job.ExpiryReason == "" {
				return "expired", nil
			}
			return job.ExpiryReason, nil
		}
		return "", nil
	default:
		return "", d.ErrIntegrity
	}
}

// DeclineRefusedUpload records CLIENT_BATTLE_DEFAULT_NO_SILENT_FALLBACK_V1
// ruling 7's prompt decline for a MID 9901 upload the wire refused before the
// upload fence. Only the attempt's own actor and an ISSUED job change anything;
// every other refusal changes nothing. The caller has already authenticated the
// actor.
func (s Service) DeclineRefusedUpload(ctx context.Context, actor identity.ActorContext, attemptID ids.UUID) error {
	if !actor.PlayerID.Valid() || attemptID.IsZero() {
		return nil
	}
	_, err := s.Runner.Run(ctx, operation.Context{}, resolveProfile(), tx.Options{Isolation: tx.RepeatableRead}, tx.RetryPolicy{MaxAttempts: 3, RetryDefiniteAbort: true}, nil, func(ctx context.Context, scope tx.Scope) error {
		current, err := s.Store.LockAttemptTx(ctx, scope.Tx, attemptID)
		if errors.Is(err, ErrAttemptNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		// CLIENT_BATTLE_DELIVERY_V1 rule 7: the prompt decline uses the same
		// actor and gameplay-context fence as the normal upload.
		if current.ActorPlayer != int64(actor.PlayerID) || current.GameplayContextID != actor.ContextID.UUID().String() {
			return nil
		}
		job, found, err := s.Store.LockClientJobTx(ctx, scope.Tx, current.ID)
		if err != nil || !found {
			return err
		}
		if job.State != d.ClientJobIssued {
			return nil
		}
		return s.declineJobTx(ctx, scope.Tx, current.ID, job, 0, d.DeclineRuntimeError)
	})
	return err
}
