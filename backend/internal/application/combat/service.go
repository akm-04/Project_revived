package combat

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	ca "gxb.local/backend/v2/internal/application/characterasset"
	d "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

var ErrAttemptNotFound = errors.New("combat: no attempt for locator; RESULT cannot create one")

type StartRequest struct {
	Actor identity.ActorContext
	// Mode is the registered I8-4 tuple this START belongs to; START refuses an
	// unregistered mode or a request that differs from its registration.
	Mode             d.ModeKey
	Locator          d.Locator
	GenerationRef    string
	StartFingerprint string
	ResultDeadline   time.Time
	Battle           BattleRequest
	// TrustProfile is the mode family's registered profile; zero is the server report.
	TrustProfile d.TrustProfile
	// Replay is the family's duplicate-terminal answer; zero is the stored report,
	// which only a server-resolved attempt has.
	Replay d.ReplaySpec
	// Package builds a client-run attempt's START package from its own stream.
	Package func(*d.Stream) (any, error)
	// Challenge replaces Battle for a client-derived minigame (Dodgeball).
	Challenge *d.Challenge
	// Members is the room roster, the convener (Actor) first; empty is a
	// single-member attempt (D24a).
	Members []identity.PlayerID
}

type Started struct {
	Attempt d.Attempt
	// Package is the stored START package; a replay returns it without drawing.
	Package    *d.StartPackage
	Superseded *d.Attempt
	Replayed   bool
}

func (r StartRequest) kind() (d.TrustProfile, d.ReplaySpec, d.ResolverStatus) {
	profile, replay := r.TrustProfile, r.Replay
	if profile == (d.TrustProfile{}) {
		profile = d.ServerReport
	}
	if replay == (d.ReplaySpec{}) && profile.ServerResolution() {
		replay = d.ReplaySpec{Response: d.ReplayStoredReport}
	}
	if profile.ServerResolution() {
		return profile, replay, d.ResolverPending
	}
	return profile, replay, d.ResolverNotRequired
}

// newAttemptKind is the tuple a NEW attempt of this registration freezes: the
// mode's new-attempt trust, its registered replay answer and the matching
// resolver status. A flagged mode never builds a ServerReport attempt; the
// request profile only proves the caller is one of the mode's accepted trusts.
func (r StartRequest) newAttemptKind(registration d.ModeRegistration) (d.TrustProfile, d.ReplaySpec, d.ResolverStatus) {
	profile, replay := registration.NewAttemptTrust(), registration.Replay
	if replay == (d.ReplaySpec{}) && profile.ServerResolution() {
		replay = d.ReplaySpec{Response: d.ReplayStoredReport}
	}
	if profile.ServerResolution() {
		return profile, replay, d.ResolverPending
	}
	return profile, replay, d.ResolverNotRequired
}

// StartTx runs inside the mode's START transaction, which holds the mode roots
// (601..608) before combat's locator lock (609). The scope must witness that
// same transaction; START commits before any resolver work.
func (s Service) StartTx(ctx context.Context, t tx.Tx, scope ca.CoherentReadScope, request StartRequest) (Started, error) {
	return s.start(ctx, t, scope, request, s.newFreezer(t, scope, request.Actor.PlayerID))
}

// StartManyTx stages several attempts of one actor in the caller transaction
// (for example the rounds of one match); owner inputs are read once and shared.
func (s Service) StartManyTx(ctx context.Context, t tx.Tx, scope ca.CoherentReadScope, requests []StartRequest) ([]Started, error) {
	if len(requests) == 0 {
		return nil, d.ErrInvalid
	}
	f := s.newFreezer(t, scope, requests[0].Actor.PlayerID)
	out := make([]Started, 0, len(requests))
	for _, r := range requests {
		if r.Actor != requests[0].Actor {
			return nil, d.ErrInvalid
		}
		started, err := s.start(ctx, t, scope, r, f)
		if err != nil {
			return nil, err
		}
		out = append(out, started)
	}
	return out, nil
}

// validateStartMode refuses a START that is not the tuple its registered mode
// declares, before anything is read or staged (PASS763 I8-REGISTRATION-TUPLE).
// A CLIENT_CAPABLE mode accepts both the server-issued profile a new attempt
// freezes and the ServerReport profile an attempt opened before the flag froze
// (CLIENT_BATTLE_ROUTE_V3 ruling 1).
func validateStartMode(registration d.ModeRegistration, request StartRequest) error {
	if request.Locator.DomainKind != registration.Family {
		return d.ErrInvalid
	}
	profile, replay, _ := request.kind()
	if !registration.AcceptsTrust(profile) || replay != registration.Replay {
		return d.ErrInvalid
	}
	if request.Battle.Context != nil && request.Battle.Context.Transform != registration.Transform {
		return d.ErrInvalid
	}
	producer := d.ProducerProfileID
	if request.Challenge != nil {
		producer = ""
	}
	if registration.Producer != producer {
		return d.ErrInvalid
	}
	return nil
}

// registration is the START tuple lookup; a native test may flag one mode
// without touching the production registry.
func (s Service) registration(key d.ModeKey) (d.ModeRegistration, bool) {
	if s.Modes != nil {
		return s.Modes(key)
	}
	return d.LookupMode(key)
}

func (s Service) start(ctx context.Context, t tx.Tx, scope ca.CoherentReadScope, request StartRequest, f *freezer) (Started, error) {
	registration, registered := s.registration(request.Mode)
	if !registered {
		return Started{}, d.ErrInvalid
	}
	if err := validateStartMode(registration, request); err != nil {
		return Started{}, err
	}
	profile, replay, status := request.newAttemptKind(registration)
	if t == nil || scope.Validate() != nil || scope.Queryer() != tx.Queryer(t) || !request.Actor.PlayerID.Valid() || request.Actor.ContextID.UUID().IsZero() || !request.Locator.Valid() || request.GenerationRef == "" || len(request.StartFingerprint) != 64 || !request.ResultDeadline.After(scope.ObservedAt) {
		return Started{}, d.ErrInvalid
	}
	unfrozenSummary := profile == d.ClientSummaryAttested && len(request.Battle.Formation) == 0
	undrawnDerivation := profile == d.ServerEntropyClientDerived && request.Package == nil
	if !profile.Registered() || request.Package != nil && profile.ServerResolution() || unfrozenSummary || undrawnDerivation {
		return Started{}, d.ErrInvalid
	}
	members, err := request.roster()
	if err != nil {
		return Started{}, err
	}
	if err = s.Store.LockLocatorTx(ctx, t, request.Locator); err != nil {
		return Started{}, err
	}
	existing, found, err := s.Store.FindUnresolvedTx(ctx, t, request.Locator)
	if err != nil {
		return Started{}, err
	}
	sameKind := found && registration.AcceptsTrust(existing.TrustProfile) && existing.Replay == replay && existing.ActorPlayer == int64(request.Actor.PlayerID)
	sameStage := sameKind && existing.StartFingerprint == request.StartFingerprint && existing.GenerationRef == request.GenerationRef
	if sameStage {
		return s.replayStartTx(ctx, t, existing, members)
	}
	if found && !(sameKind && profile.Supersedes()) {
		return Started{}, d.ErrStartConflict
	}
	if err = s.contentPin(ctx, scope); err != nil {
		return Started{}, err
	}
	if err = f.admit(ctx, request.Locator, members, request.Battle); err != nil {
		return Started{}, err
	}
	snapshot, err := f.freeze(ctx, request.Locator, request.Battle, request.Challenge, profile, registration.EntropyPolicy())
	if err != nil {
		return Started{}, err
	}
	raw, hash, err := snapshot.Canonical()
	if err != nil {
		return Started{}, err
	}
	if err = s.Store.InsertSnapshotTx(ctx, t, hash, raw); err != nil {
		return Started{}, err
	}
	id, err := ids.NewUUID()
	if err != nil {
		return Started{}, err
	}
	version, key, err := s.Keys.Current()
	if err != nil {
		return Started{}, fmt.Errorf("%w: %v", d.ErrKeyUnavailable, err)
	}
	// Derive once now so a missing or short key refuses START before commit.
	root, err := d.EntropyRoot(key, id, hash)
	if err != nil {
		return Started{}, err
	}
	attempt := d.Attempt{ID: id, Locator: request.Locator, ActorPlayer: int64(request.Actor.PlayerID), GameplayContextID: request.Actor.ContextID.UUID().String(), GenerationRef: request.GenerationRef,
		StartFingerprint: request.StartFingerprint, TrustProfile: profile, Replay: replay, SupersedesAttemptID: existing.ID, SnapshotHash: hash, EntropyKeyVersion: version, RulesCorpusID: s.Rules.ID(),
		ResolverStatus: status, State: d.Staged, StartedAt: scope.ObservedAt.UTC(), ResultDeadline: request.ResultDeadline.UTC(), StateVersion: 1}
	if err = attempt.Validate(); err != nil {
		return Started{}, err
	}
	started := Started{Attempt: attempt}
	if found {
		if started.Superseded, err = s.supersedeTx(ctx, t, existing.ID, id, scope.ObservedAt); err != nil {
			return Started{}, err
		}
	}
	if err = s.Store.InsertAttemptTx(ctx, t, attempt); err != nil {
		return Started{}, err
	}
	if len(members) > 0 {
		if err = s.Store.InsertMembersTx(ctx, t, id, members); err != nil {
			return Started{}, err
		}
	}
	if request.Package == nil {
		return started, nil
	}
	started.Package, err = s.issuePackageTx(ctx, t, id, root, request.Package)
	return started, err
}

// replayStartTx answers a same-stage START with the frozen attempt and its
// stored package; nothing is drawn or frozen again (PASS120 DropPlan replay).
// A changed roster is a different START.
func (s Service) replayStartTx(ctx context.Context, t tx.Tx, existing d.Attempt, members []int64) (Started, error) {
	stored, err := s.Store.ReadMembersTx(ctx, t, existing.ID)
	if err != nil {
		return Started{}, err
	}
	if !slices.Equal(stored, members) {
		return Started{}, d.ErrStartConflict
	}
	started := Started{Attempt: existing, Replayed: true}
	if existing.TrustProfile.ServerResolution() {
		return started, nil
	}
	pack, found, err := s.Store.ReadStartPackageTx(ctx, t, existing.ID)
	if found {
		started.Package = &pack
	}
	return started, err
}

func (s Service) supersedeTx(ctx context.Context, t tx.Tx, open, successor ids.UUID, at time.Time) (*d.Attempt, error) {
	current, err := s.Store.LockAttemptTx(ctx, t, open)
	if err != nil {
		return nil, err
	}
	next, err := current.Supersede(successor, at)
	if err != nil {
		return nil, err
	}
	return &next, s.Store.SaveAttemptTx(ctx, t, next, current.StateVersion)
}

func (s Service) issuePackageTx(ctx context.Context, t tx.Tx, attempt ids.UUID, root [32]byte, build func(*d.Stream) (any, error)) (*d.StartPackage, error) {
	stream := d.NewStream(d.PackageRoot(root))
	value, err := build(stream)
	if err != nil {
		return nil, err
	}
	canonical, err := d.CanonicalJSON(value)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", d.ErrInvalid, err)
	}
	pack := d.StartPackage{AttemptID: attempt, Policy: d.StartPackagePolicy, Draws: stream.Draws, Canonical: canonical}
	if err = pack.Validate(); err != nil {
		return nil, err
	}
	return &pack, s.Store.InsertStartPackageTx(ctx, t, pack)
}

// contentPin requires the operation's pinned revision to be active and built
// from the same source archive as the embedded rules corpus.
func (s Service) contentPin(ctx context.Context, scope ca.CoherentReadScope) error {
	active, err := s.Content.ActiveRevision(ctx, scope.Queryer())
	if err != nil {
		return err
	}
	archive, err := s.Content.SourceArchiveTx(ctx, scope.Queryer(), scope.ContentRevision)
	if err != nil {
		return err
	}
	if active != scope.ContentRevision || archive != s.Rules.SourceArchiveSHA256() {
		return d.ErrContentMismatch
	}
	return nil
}

// StartEvidenceTx is positive evidence for an ambiguous START commit.
func (s Service) StartEvidenceTx(ctx context.Context, q tx.Queryer, locator d.Locator, fingerprint string) (d.Attempt, bool, error) {
	a, found, err := s.Store.FindUnresolvedTx(ctx, q, locator)
	if err != nil || !found || a.StartFingerprint != fingerprint {
		return d.Attempt{}, false, err
	}
	return a, true, nil
}

type Resolved struct {
	Attempt    d.Attempt
	Resolution d.Resolution
	Report     []byte
}

// corpusRetired is the permanent failure of a staged attempt whose frozen rules
// corpus is no longer deployed.
const corpusRetired = "RULES_CORPUS_RETIRED"

func resolveProfile() tx.Profile {
	return tx.Profile{Name: "combat-resolution", AcquireTimeout: 2 * time.Second, LockTimeout: 2 * time.Second, StatementTimeout: 5 * time.Second, TransactionTimeout: 10 * time.Second, CleanupTimeout: 2 * time.Second, ReconcileTimeout: 5 * time.Second, OperationTimeout: 20 * time.Second}
}

// Resolve runs after START commits and holds no database lock while the
// worker runs. A replay loads the persisted resolution and never reruns entropy.
func (s Service) Resolve(ctx context.Context, op operation.Context, attemptID ids.UUID) (Resolved, error) {
	return s.resolve(ctx, op, attemptID, nil)
}

// resolve is Resolve with the optional explicit request decision. A nil
// decision is the SERVER path: no gate runs and no job is issued, which is what
// every background caller and ResolveDetached get by construction.
func (s Service) resolve(ctx context.Context, op operation.Context, attemptID ids.UUID, decision *ClientBattleDecision) (Resolved, error) {
	if s.Samples != nil {
		started := time.Now()
		defer func() { s.Samples.ObserveResolve(time.Since(started)) }()
	}
	attempt, found, err := s.Store.ReadAttemptTx(ctx, s.Fresh, attemptID)
	if err != nil {
		return Resolved{}, err
	}
	if !found {
		return Resolved{}, ErrAttemptNotFound
	}
	if attempt.State != d.Staged && attempt.ResolutionHash == "" || attempt.ResolverStatus == d.ResolverNotRequired {
		return Resolved{Attempt: attempt}, d.ErrNotReady
	}
	if attempt.State != d.Staged {
		return s.loadTx(ctx, s.Fresh, attempt)
	}
	if !attempt.Runnable() {
		return Resolved{Attempt: attempt}, fmt.Errorf("%w: %s", d.ErrResolverPermanent, attempt.ResolverFailure)
	}
	// CLIENT_BATTLE_ROUTE_V3 ruling 3: only an explicit request decision opens
	// the eligibility gate and the job issue, and it must do so before any
	// worker is dispatched. A nil decision continues on the SERVER path.
	if decision != nil {
		deferred, err := s.issueClientJob(ctx, op, attempt.ID, *decision)
		if err != nil {
			return Resolved{}, err
		}
		if deferred != nil {
			return Resolved{}, deferred
		}
		attempt, found, err = s.Store.ReadAttemptTx(ctx, s.Fresh, attemptID)
		if err != nil {
			return Resolved{}, err
		}
		if !found {
			return Resolved{}, ErrAttemptNotFound
		}
		if attempt.State != d.Staged {
			return s.loadTx(ctx, s.Fresh, attempt)
		}
		if !attempt.Runnable() {
			return Resolved{Attempt: attempt}, fmt.Errorf("%w: %s", d.ErrResolverPermanent, attempt.ResolverFailure)
		}
	}
	// CLIENT_BATTLE_ROUTE_V3 ruling 5 step 5: before dispatching a worker, read
	// the same persisted decision every caller reads. An unexpired ISSUED job or
	// an UPLOADED one belongs to the client, so the server caller waits as it
	// does for a busy attempt. A job past its deadline is expired before the
	// worker runs, with the fallback the tuning names in that transaction
	// (CLIENT_BATTLE_DEFAULT_NO_SILENT_FALLBACK_V1 ruling 4).
	jobDecision, err := s.clientJobDecision(ctx, op, attempt.ID)
	if err != nil {
		return Resolved{}, err
	}
	if jobDecision.Busy {
		return Resolved{Attempt: attempt}, d.ErrNotReady
	}
	if jobDecision.FailureReason != "" {
		reason := clientBattleFailedCode + ":" + jobDecision.FailureReason
		return Resolved{}, errors.Join(fmt.Errorf("%w: %s", d.ErrResolverPermanent, reason), s.recordFailure(ctx, op, attempt.ID, true, reason))
	}
	// The worker only runs the deployed corpus; an attempt frozen under another
	// one can never reproduce its battle (D25c).
	if attempt.RulesCorpusID != s.Rules.ID() {
		retired := fmt.Errorf("%w: %s", d.ErrResolverPermanent, corpusRetired)
		return Resolved{}, errors.Join(retired, s.recordFailure(ctx, op, attempt.ID, true, corpusRetired))
	}
	snapshot, err := s.Store.ReadSnapshotTx(ctx, s.Fresh, attempt.SnapshotHash)
	if err != nil {
		return Resolved{}, err
	}
	frozen, err := d.DecodeSnapshot(snapshot, attempt.SnapshotHash)
	if err != nil {
		return Resolved{}, err
	}
	key, err := s.Keys.Key(attempt.EntropyKeyVersion)
	if err != nil {
		return Resolved{}, fmt.Errorf("%w: %v", d.ErrKeyUnavailable, err)
	}
	root, err := d.EntropyRoot(key, attempt.ID, attempt.SnapshotHash)
	if err != nil {
		return Resolved{}, err
	}
	output, workerErr := s.Worker.Resolve(ctx, snapshot, attempt.SnapshotHash, root)
	if errors.Is(workerErr, ErrWorkerSaturated) {
		return Resolved{}, workerErr
	}
	if workerErr != nil {
		permanent := errors.Is(workerErr, d.ErrResolverPermanent)
		if !permanent && !errors.Is(workerErr, d.ErrResolverRetryable) {
			workerErr = fmt.Errorf("%w: %v", d.ErrResolverRetryable, workerErr)
		}
		return Resolved{}, errors.Join(workerErr, s.recordFailure(ctx, op, attempt.ID, permanent, workerErr.Error()))
	}
	// CLIENT_BATTLE_ROUTE_V3 ruling 11: a server result of an attempt whose
	// frozen stream is the client engine's stores version 2 with the actual
	// policy, because version 1 can only derive the legacy HMAC stream. Every
	// legacy stream keeps version 1 and its frozen bytes and hash.
	resolution := d.Resolution{AttemptID: attempt.ID.String(), SnapshotHash: attempt.SnapshotHash, RulesCorpusID: output.CorpusID, Outcome: output.Outcome,
		ReportSHA256: d.ReportHash(output.Report), ReportBytes: int64(len(output.Report)), ReportEncoding: d.ReportEncoding, EntropyDraws: output.EntropyDraws, EntropyReseeds: output.EntropyReseeds,
		EvidenceVersion: d.ResolutionEvidenceV1, Producer: d.ProducerServerWorkerV1, StreamPolicy: d.EntropyPolicyVersion, EngineABI: d.EngineABINone}
	if frozen.EntropyPolicy == d.ClientEntropyPolicyVersion {
		resolution.EvidenceVersion = d.ResolutionEvidenceV2
		resolution.StreamPolicy = d.ClientEntropyPolicyVersion
	}
	if err = resolution.Validate(attempt, output.Report); err != nil {
		return Resolved{}, err
	}
	hash, _, err := resolution.CanonicalResolution(resolution.EvidenceVersion)
	if err != nil {
		return Resolved{}, err
	}
	var out Resolved
	var fallbackFailure string
	evidence := resolutionEvidence{store: s.Store, reader: s.Fresh, attempt: attempt.ID, hash: hash}
	result, err := s.Runner.Run(ctx, op, resolveProfile(), tx.Options{Isolation: tx.RepeatableRead}, tx.RetryPolicy{MaxAttempts: 3, RetryDefiniteAbort: true}, evidence, func(ctx context.Context, scope tx.Scope) error {
		current, err := s.Store.LockAttemptTx(ctx, scope.Tx, attempt.ID)
		if err != nil {
			return err
		}
		if current.State != d.Staged {
			if current.ResolutionHash != hash {
				return d.ErrIntegrity
			}
			out = Resolved{Attempt: current, Resolution: resolution, Report: output.Report}
			return nil
		}
		failed, err := s.serverFallbackTx(ctx, scope.Tx, current.ID)
		if err != nil {
			return err
		}
		if failed != "" {
			// The job became a NONE decision while the worker ran; commit the
			// expiry and store no server result (ruling 4).
			fallbackFailure = failed
			return nil
		}
		next, err := current.Resolve(hash)
		if err != nil {
			return err
		}
		if err = s.Store.InsertResolutionTx(ctx, scope.Tx, hash, resolution, output.Report); err != nil {
			return err
		}
		out = Resolved{Attempt: next, Resolution: resolution, Report: output.Report}
		return s.Store.SaveAttemptTx(ctx, scope.Tx, next, current.StateVersion)
	})
	if err != nil {
		return Resolved{}, err
	}
	if fallbackFailure != "" {
		reason := clientBattleFailedCode + ":" + fallbackFailure
		return Resolved{}, errors.Join(fmt.Errorf("%w: %s", d.ErrResolverPermanent, reason), s.recordFailure(ctx, op, attempt.ID, true, reason))
	}
	if result.Reconciled {
		return s.loadByID(ctx, attempt.ID)
	}
	return out, nil
}

func (s Service) recordFailure(ctx context.Context, op operation.Context, id ids.UUID, permanent bool, reason string) error {
	if len(reason) > 512 {
		reason = reason[:512]
	}
	_, err := s.Runner.Run(ctx, op, resolveProfile(), tx.Options{Isolation: tx.RepeatableRead}, tx.RetryPolicy{MaxAttempts: 3, RetryDefiniteAbort: true}, nil, func(ctx context.Context, scope tx.Scope) error {
		current, err := s.Store.LockAttemptTx(ctx, scope.Tx, id)
		if err != nil || !current.Runnable() {
			return err
		}
		next, err := current.FailResolution(permanent, reason)
		if err != nil {
			return err
		}
		return s.Store.SaveAttemptTx(ctx, scope.Tx, next, current.StateVersion)
	})
	return err
}

func (s Service) loadByID(ctx context.Context, id ids.UUID) (Resolved, error) {
	attempt, found, err := s.Store.ReadAttemptTx(ctx, s.Fresh, id)
	if err != nil {
		return Resolved{}, err
	}
	if !found || attempt.State == d.Staged {
		return Resolved{}, d.ErrNotReady
	}
	return s.loadTx(ctx, s.Fresh, attempt)
}

// resolutionEvidence resolves an ambiguous resolution COMMIT only from the
// positive postcondition: the attempt carries this exact resolution hash.
type resolutionEvidence struct {
	store   Store
	reader  tx.Queryer
	attempt ids.UUID
	hash    string
}

func (e resolutionEvidence) Resolve(ctx context.Context, _ tx.ResolutionRequest) (tx.Resolution, error) {
	a, found, err := e.store.ReadAttemptTx(ctx, e.reader, e.attempt)
	if err != nil {
		return tx.Resolution{State: tx.ResolutionUnknown}, err
	}
	if found && a.ResolutionHash == e.hash {
		return tx.Resolution{State: tx.ResolutionCommitted, Evidence: a.ResolutionHash}, nil
	}
	return tx.Resolution{State: tx.ResolutionUnknown}, nil
}

type TerminalRequest struct {
	Locator           d.Locator
	GenerationRef     string
	TerminalKind      string
	SemanticReceiptID string
	At                time.Time
}

type Settled struct {
	Resolved
	Replayed bool
}

// TerminalTx runs inside the mode's terminal transaction after the mode roots
// and before I5 Grant locks. It settles once; a repeat with the same semantic
// receipt reconstructs the recorded result without a second settlement.
func (s Service) TerminalTx(ctx context.Context, t tx.Tx, request TerminalRequest) (Settled, error) {
	if t == nil || !request.Locator.Valid() || request.GenerationRef == "" || request.TerminalKind == "" || request.SemanticReceiptID == "" || request.At.IsZero() {
		return Settled{}, d.ErrInvalid
	}
	if err := s.Store.LockLocatorTx(ctx, t, request.Locator); err != nil {
		return Settled{}, err
	}
	open, found, err := s.Store.FindUnresolvedTx(ctx, t, request.Locator)
	if err != nil {
		return Settled{}, err
	}
	if !found {
		done, found, err := s.Store.FindTerminalTx(ctx, t, request.Locator, request.SemanticReceiptID)
		if err != nil {
			return Settled{}, err
		}
		if !found {
			return Settled{}, ErrAttemptNotFound
		}
		if done.TerminalKind != request.TerminalKind || done.ResolutionHash == "" {
			return Settled{}, d.ErrStale
		}
		resolved, err := s.loadTx(ctx, t, done)
		return Settled{Resolved: resolved, Replayed: true}, err
	}
	if open.GenerationRef != request.GenerationRef {
		return Settled{}, d.ErrStale
	}
	if open.State != d.ResolutionReady {
		return Settled{}, d.ErrNotReady
	}
	current, err := s.Store.LockAttemptTx(ctx, t, open.ID)
	if err != nil {
		return Settled{}, err
	}
	next, err := current.Terminate(request.TerminalKind, request.SemanticReceiptID, request.At)
	if err != nil {
		return Settled{}, err
	}
	if err = s.Store.SaveAttemptTx(ctx, t, next, current.StateVersion); err != nil {
		return Settled{}, err
	}
	resolved, err := s.loadTx(ctx, t, next)
	return Settled{Resolved: resolved}, err
}

type Closed struct {
	Attempt  d.Attempt
	Replayed bool
}

// CloseTx ends the locator's unresolved attempt without settlement inside the
// mode's transaction, under the mode's own expiry or supersession rule. Only a
// permanently failed attempt or one past its result deadline is closable.
func (s Service) CloseTx(ctx context.Context, t tx.Tx, request TerminalRequest) (Closed, error) {
	if t == nil || !request.Locator.Valid() || request.GenerationRef == "" || request.TerminalKind == "" || request.SemanticReceiptID == "" || request.At.IsZero() {
		return Closed{}, d.ErrInvalid
	}
	if err := s.Store.LockLocatorTx(ctx, t, request.Locator); err != nil {
		return Closed{}, err
	}
	open, found, err := s.Store.FindUnresolvedTx(ctx, t, request.Locator)
	if err != nil {
		return Closed{}, err
	}
	if !found {
		done, found, err := s.Store.FindTerminalTx(ctx, t, request.Locator, request.SemanticReceiptID)
		if err != nil || !found {
			return Closed{}, errors.Join(err, ErrAttemptNotFound)
		}
		if done.TerminalKind != request.TerminalKind {
			return Closed{}, d.ErrStale
		}
		return Closed{Attempt: done, Replayed: true}, nil
	}
	if open.GenerationRef != request.GenerationRef {
		return Closed{}, d.ErrStale
	}
	// A replayed close whose receipt already closed an earlier attempt must not close this successor (A-058).
	_, used, err := s.Store.FindTerminalTx(ctx, t, request.Locator, request.SemanticReceiptID)
	if err != nil {
		return Closed{}, err
	}
	if used {
		return Closed{}, d.ErrStale
	}
	current, err := s.Store.LockAttemptTx(ctx, t, open.ID)
	if err != nil {
		return Closed{}, err
	}
	next, err := current.Close(request.TerminalKind, request.SemanticReceiptID, request.At)
	if err != nil {
		return Closed{}, err
	}
	return Closed{Attempt: next}, s.Store.SaveAttemptTx(ctx, t, next, current.StateVersion)
}

// CloseFailedRunTx closes every unresolved attempt of one failed run inside
// the mode's transaction. It exists for a run whose required round failed
// permanently: the remaining Staged and ResolutionReady rounds are siblings of
// that failure and may close before their result deadline, while a run with no
// permanent failure stays protected by the ordinary closable rule.
func (s Service) CloseFailedRunTx(ctx context.Context, t tx.Tx, requests []TerminalRequest) ([]Closed, error) {
	if t == nil || len(requests) == 0 {
		return nil, d.ErrInvalid
	}
	ordered := append([]TerminalRequest(nil), requests...)
	for _, request := range ordered {
		if !validTerminalRequest(request) {
			return nil, d.ErrInvalid
		}
	}
	slices.SortFunc(ordered, func(left, right TerminalRequest) int {
		if order := cmp.Compare(left.Locator.DomainKind, right.Locator.DomainKind); order != 0 {
			return order
		}
		if order := cmp.Compare(left.Locator.AuthorityScope, right.Locator.AuthorityScope); order != 0 {
			return order
		}
		return cmp.Compare(left.Locator.DomainLocator, right.Locator.DomainLocator)
	})
	for _, request := range ordered {
		if err := s.Store.LockLocatorTx(ctx, t, request.Locator); err != nil {
			return nil, err
		}
	}
	type failedRunAttempt struct {
		request TerminalRequest
		open    d.Attempt
		found   bool
	}
	attempts := make([]failedRunAttempt, len(ordered))
	permanentFailure := false
	allClosable := true
	anyOpen := false
	for index, request := range ordered {
		open, found, err := s.Store.FindUnresolvedTx(ctx, t, request.Locator)
		if err != nil {
			return nil, err
		}
		attempts[index] = failedRunAttempt{request: request, open: open, found: found}
		if !found {
			continue
		}
		anyOpen = true
		if open.State == d.Staged && open.ResolverStatus == d.ResolverPermanentFailed {
			permanentFailure = true
		}
		if !open.Closable(request.At) {
			allClosable = false
		}
	}
	if anyOpen && !permanentFailure && !allClosable {
		return nil, d.ErrStale
	}
	closed := make([]Closed, 0, len(attempts))
	for _, item := range attempts {
		if !item.found {
			done, found, err := s.Store.FindTerminalTx(ctx, t, item.request.Locator, item.request.SemanticReceiptID)
			if err != nil || !found {
				return nil, errors.Join(err, ErrAttemptNotFound)
			}
			if done.TerminalKind != item.request.TerminalKind {
				return nil, d.ErrStale
			}
			closed = append(closed, Closed{Attempt: done, Replayed: true})
			continue
		}
		if item.open.GenerationRef != item.request.GenerationRef {
			return nil, d.ErrStale
		}
		_, used, err := s.Store.FindTerminalTx(ctx, t, item.request.Locator, item.request.SemanticReceiptID)
		if err != nil {
			return nil, err
		}
		if used {
			return nil, d.ErrStale
		}
		current, err := s.Store.LockAttemptTx(ctx, t, item.open.ID)
		if err != nil {
			return nil, err
		}
		next := current
		if current.Closable(item.request.At) {
			next, err = current.Close(item.request.TerminalKind, item.request.SemanticReceiptID, item.request.At)
		} else {
			next, err = current.CloseSiblingOfFailedRun(item.request.TerminalKind, item.request.SemanticReceiptID, item.request.At)
		}
		if err != nil {
			return nil, err
		}
		if err = s.Store.SaveAttemptTx(ctx, t, next, current.StateVersion); err != nil {
			return nil, err
		}
		closed = append(closed, Closed{Attempt: next})
	}
	return closed, nil
}

func validTerminalRequest(request TerminalRequest) bool {
	return request.Locator.Valid() && request.GenerationRef != "" && request.TerminalKind != "" &&
		request.SemanticReceiptID != "" && !request.At.IsZero()
}

type AttestRequest struct {
	TerminalRequest
	ValidatorID      string
	ValidatorVersion int
	Verdict          d.Verdict
	Summary          any
}

type Attested struct {
	Attempt     d.Attempt
	Attestation d.Attestation
	Replayed    bool
}

// AttestTx ends the locator's client-run attempt inside the mode's RESULT
// transaction with the mode validator's verdict. A duplicate with the same
// semantic receipt returns the stored attestation and the attempt's pinned
// replay spec, writing nothing (FightExist).
func (s Service) AttestTx(ctx context.Context, t tx.Tx, request AttestRequest) (Attested, error) {
	if t == nil || !request.Locator.Valid() || request.GenerationRef == "" || request.TerminalKind == "" || request.SemanticReceiptID == "" || request.At.IsZero() {
		return Attested{}, d.ErrInvalid
	}
	if err := s.Store.LockLocatorTx(ctx, t, request.Locator); err != nil {
		return Attested{}, err
	}
	open, found, err := s.Store.FindUnresolvedTx(ctx, t, request.Locator)
	if err != nil {
		return Attested{}, err
	}
	if !found {
		return s.attestedTx(ctx, t, request)
	}
	if open.GenerationRef != request.GenerationRef {
		return Attested{}, d.ErrStale
	}
	current, err := s.Store.LockAttemptTx(ctx, t, open.ID)
	if err != nil {
		return Attested{}, err
	}
	next, err := current.Attest(request.TerminalKind, request.SemanticReceiptID, request.At)
	if err != nil {
		return Attested{}, err
	}
	summary, err := d.CanonicalJSON(request.Summary)
	if err != nil {
		return Attested{}, fmt.Errorf("%w: %v", d.ErrInvalid, err)
	}
	attestation := d.Attestation{AttemptID: next.ID, ValidatorID: request.ValidatorID, ValidatorVersion: request.ValidatorVersion, Verdict: request.Verdict, Summary: summary, RecordedAt: request.At.UTC()}
	if err = attestation.Validate(); err != nil {
		return Attested{}, err
	}
	if err = s.Store.SaveAttemptTx(ctx, t, next, current.StateVersion); err != nil {
		return Attested{}, err
	}
	return Attested{Attempt: next, Attestation: attestation}, s.Store.InsertAttestationTx(ctx, t, attestation)
}

func (s Service) attestedTx(ctx context.Context, t tx.Tx, request AttestRequest) (Attested, error) {
	done, found, err := s.Store.FindTerminalTx(ctx, t, request.Locator, request.SemanticReceiptID)
	if err != nil || !found {
		return Attested{}, errors.Join(err, ErrAttemptNotFound)
	}
	if done.TerminalKind != request.TerminalKind || done.ResolverStatus != d.ResolverNotRequired {
		return Attested{}, d.ErrStale
	}
	attestation, err := s.Store.ReadAttestationTx(ctx, t, done.ID)
	return Attested{Attempt: done, Attestation: attestation, Replayed: true}, err
}

type SummaryRequest struct {
	Locator       d.Locator
	GenerationRef string
	// TerminalKind is the mode's kind for an accepted summary; a rejected one
	// closes as d.RejectedKind.
	TerminalKind string
	At           time.Time
	Policy       d.SummaryPolicy
	Summary      d.Summary
}

type SummaryAttested struct {
	Attempt        d.Attempt
	Attestation    d.Attestation
	ReportProgress d.ReportProgress
	// Drained answers a RESULT matching no open attempt of this generation
	// within its deadline (a duplicate, unmatched or late RESULT): nothing is
	// written and the mode answers with its family replay spec (PASS120).
	Drained bool
}

// AttestSummaryTx closes the locator's CLIENT_SUMMARY_ATTESTED attempt inside
// the mode's RESULT transaction with the family policy's verdict over the
// frozen snapshot. The receipt is the attempt's own, so identical summaries of
// later attempts never collide; a late old RESULT after a newer START is
// judged against the newest snapshot (no client token exists).
func (s Service) AttestSummaryTx(ctx context.Context, t tx.Tx, request SummaryRequest) (SummaryAttested, error) {
	if !request.Policy.Valid() {
		return SummaryAttested{}, d.ErrInvalid
	}
	judge := func(snapshot d.Snapshot, _ d.DrawPackage) (d.Verdict, string) {
		return request.Policy.Judge(snapshot, request.Summary)
	}
	return s.attestJudgedTx(ctx, t, judgedResult{locator: request.Locator, generation: request.GenerationRef, kind: request.TerminalKind, at: request.At,
		profile: d.ClientSummaryAttested, validatorID: request.Policy.ID, validatorVersion: request.Policy.Version, evidence: request.Summary, judge: judge})
}

type ReportRequest struct {
	Locator       d.Locator
	GenerationRef string
	// TerminalKind is the mode's kind for an accepted report; a rejected one
	// closes as d.RejectedKind.
	TerminalKind string
	At           time.Time
	Policy       d.ReportPolicy
	Report       d.Report
}

// AttestReportTx closes the locator's CLIENT_FULL_REPORT_ATTESTED attempt with
// the family policy's verdict over the frozen snapshot, under the same drain,
// rejection and receipt rules as AttestSummaryTx. A non-finite report is
// refused before any write.
func (s Service) AttestReportTx(ctx context.Context, t tx.Tx, request ReportRequest) (SummaryAttested, error) {
	if !request.Policy.Valid() || !request.Report.Finite() {
		return SummaryAttested{}, d.ErrInvalid
	}
	progress := d.ReportProgress{}
	judge := func(snapshot d.Snapshot, _ d.DrawPackage) (d.Verdict, string) {
		verdict, reason, position := request.Policy.JudgeWithProgress(snapshot, request.Report)
		progress = position
		return verdict, reason
	}
	result, err := s.attestJudgedTx(ctx, t, judgedResult{locator: request.Locator, generation: request.GenerationRef, kind: request.TerminalKind, at: request.At,
		profile: d.ClientFullReportAttested, validatorID: request.Policy.ID, validatorVersion: request.Policy.Version, evidence: request.Report, judge: judge})
	result.ReportProgress = progress
	return result, err
}

type DerivedRequest struct {
	Locator       d.Locator
	GenerationRef string
	// TerminalKind is the mode's kind for accepted claims; rejected ones close
	// as d.RejectedKind.
	TerminalKind string
	At           time.Time
	Policy       d.DrawPolicy
	Derivation   d.Derivation
}

// AttestDerivedTx closes the locator's SERVER_ENTROPY_CLIENT_DERIVED attempt
// with the claims checked against its stored START draws and frozen challenge,
// under the AttestSummaryTx drain, rejection and receipt rules. A RESULT under
// another policy version than the START drew is refused before any write.
func (s Service) AttestDerivedTx(ctx context.Context, t tx.Tx, request DerivedRequest) (SummaryAttested, error) {
	if !request.Policy.Valid() {
		return SummaryAttested{}, d.ErrInvalid
	}
	judge := func(snapshot d.Snapshot, pack d.DrawPackage) (d.Verdict, string) {
		return pack.Judge(snapshot, request.Derivation)
	}
	return s.attestJudgedTx(ctx, t, judgedResult{locator: request.Locator, generation: request.GenerationRef, kind: request.TerminalKind, at: request.At,
		profile: d.ServerEntropyClientDerived, validatorID: request.Policy.ID, validatorVersion: request.Policy.Version, evidence: request.Derivation, judge: judge, draws: &request.Policy})
}

type PracticeRequest struct {
	Locator       d.Locator
	GenerationRef string
	At            time.Time
}

type PracticeEnded struct {
	Attempt d.Attempt
	// Drained has the AttestSummaryTx meaning: nothing is written.
	Drained bool
}

// EndPracticeTx closes the locator's PRACTICE_NO_VALUE attempt on its RESULT
// as d.PracticeKind with no attestation; nothing it returns carries value.
func (s Service) EndPracticeTx(ctx context.Context, t tx.Tx, request PracticeRequest) (PracticeEnded, error) {
	open, drained, err := s.openForResultTx(ctx, t, request.Locator, request.GenerationRef, request.At)
	if err != nil || drained {
		return PracticeEnded{Drained: drained}, err
	}
	if open.TrustProfile != d.PracticeNoValue {
		return PracticeEnded{}, d.ErrStale
	}
	current, err := s.Store.LockAttemptTx(ctx, t, open.ID)
	if err != nil {
		return PracticeEnded{}, err
	}
	next, err := current.EndPractice(request.At)
	if err != nil {
		return PracticeEnded{}, err
	}
	return PracticeEnded{Attempt: next}, s.Store.SaveAttemptTx(ctx, t, next, current.StateVersion)
}

// openForResultTx locks the locator and finds the attempt a RESULT addresses;
// drained means none is open for this generation within its deadline.
func (s Service) openForResultTx(ctx context.Context, t tx.Tx, locator d.Locator, generation string, at time.Time) (d.Attempt, bool, error) {
	if t == nil || !locator.Valid() || generation == "" || at.IsZero() {
		return d.Attempt{}, false, d.ErrInvalid
	}
	if err := s.Store.LockLocatorTx(ctx, t, locator); err != nil {
		return d.Attempt{}, false, err
	}
	open, found, err := s.Store.FindUnresolvedTx(ctx, t, locator)
	if err != nil {
		return d.Attempt{}, false, err
	}
	drained := !found || open.GenerationRef != generation || !at.Before(open.ResultDeadline)
	return open, drained, nil
}

type judgedResult struct {
	locator          d.Locator
	generation       string
	kind             string
	at               time.Time
	profile          d.TrustProfile
	validatorID      string
	validatorVersion int
	evidence         any
	judge            func(d.Snapshot, d.DrawPackage) (d.Verdict, string)
	// draws is the policy a client-derived RESULT is judged under; its START
	// package must have been drawn by it.
	draws *d.DrawPolicy
}

func (s Service) attestJudgedTx(ctx context.Context, t tx.Tx, result judgedResult) (SummaryAttested, error) {
	if result.kind == "" || result.kind == d.RejectedKind {
		return SummaryAttested{}, d.ErrInvalid
	}
	open, drained, err := s.openForResultTx(ctx, t, result.locator, result.generation, result.at)
	if err != nil || drained {
		return SummaryAttested{Drained: drained}, err
	}
	if open.TrustProfile != result.profile {
		return SummaryAttested{}, d.ErrStale
	}
	raw, err := s.Store.ReadSnapshotTx(ctx, t, open.SnapshotHash)
	if err != nil {
		return SummaryAttested{}, err
	}
	snapshot, err := d.DecodeSnapshot(raw, open.SnapshotHash)
	if err != nil {
		return SummaryAttested{}, err
	}
	pack, err := s.drawPackageTx(ctx, t, open.ID, result.draws)
	if err != nil {
		return SummaryAttested{}, err
	}
	verdict, reason := result.judge(snapshot, pack)
	kind := result.kind
	if verdict == d.VerdictRejected {
		kind = d.RejectedKind
	}
	current, err := s.Store.LockAttemptTx(ctx, t, open.ID)
	if err != nil {
		return SummaryAttested{}, err
	}
	next, err := current.Attest(kind, "attest:"+current.ID.String(), result.at)
	if err != nil {
		return SummaryAttested{}, err
	}
	summary, err := d.CanonicalJSON(d.SummaryRecord{Summary: result.evidence, Reason: reason})
	if err != nil {
		return SummaryAttested{}, fmt.Errorf("%w: %v", d.ErrInvalid, err)
	}
	attestation := d.Attestation{AttemptID: next.ID, ValidatorID: result.validatorID, ValidatorVersion: result.validatorVersion, Verdict: verdict, Summary: summary, RecordedAt: result.at.UTC()}
	if err = attestation.Validate(); err != nil {
		return SummaryAttested{}, err
	}
	if err = s.Store.SaveAttemptTx(ctx, t, next, current.StateVersion); err != nil {
		return SummaryAttested{}, err
	}
	return SummaryAttested{Attempt: next, Attestation: attestation}, s.Store.InsertAttestationTx(ctx, t, attestation)
}

// drawPackageTx reads the attempt's START draws when the RESULT is judged
// under a draw policy; a package of another policy version is ErrStale.
func (s Service) drawPackageTx(ctx context.Context, t tx.Tx, attempt ids.UUID, policy *d.DrawPolicy) (d.DrawPackage, error) {
	if policy == nil {
		return d.DrawPackage{}, nil
	}
	stored, found, err := s.Store.ReadStartPackageTx(ctx, t, attempt)
	if err != nil {
		return d.DrawPackage{}, err
	}
	if !found {
		return d.DrawPackage{}, d.ErrIntegrity
	}
	pack, err := d.DecodeDrawPackage(stored)
	if err != nil {
		return d.DrawPackage{}, err
	}
	if !policy.Issued(pack) {
		return d.DrawPackage{}, d.ErrStale
	}
	return pack, nil
}

func (s Service) loadTx(ctx context.Context, q tx.Queryer, attempt d.Attempt) (Resolved, error) {
	resolution, report, err := s.Store.ReadResolutionTx(ctx, q, attempt.ResolutionHash)
	if err != nil {
		return Resolved{}, err
	}
	if err = resolution.Validate(attempt, report); err != nil {
		return Resolved{}, err
	}
	return Resolved{Attempt: attempt, Resolution: resolution, Report: report}, nil
}

// TerminalEvidenceTx is positive evidence for an ambiguous terminal commit.
func (s Service) TerminalEvidenceTx(ctx context.Context, q tx.Queryer, locator d.Locator, semanticReceiptID string) (d.Attempt, bool, error) {
	return s.Store.FindTerminalTx(ctx, q, locator, semanticReceiptID)
}

// ResultTx reads a terminal attempt's persisted resolution and report for replay.
func (s Service) ResultTx(ctx context.Context, q tx.Queryer, id ids.UUID) (Resolved, error) {
	attempt, found, err := s.Store.ReadAttemptTx(ctx, q, id)
	if err != nil {
		return Resolved{}, err
	}
	if !found {
		return Resolved{}, ErrAttemptNotFound
	}
	if attempt.State != d.Terminal || attempt.ResolutionHash == "" {
		return Resolved{Attempt: attempt}, d.ErrNotReady
	}
	return s.loadTx(ctx, q, attempt)
}

// ReplayTx serves a player replay of a terminal report while the mode's
// retention keeps it; false is the mode's out-of-date answer, never a rewrite.
func (s Service) ReplayTx(ctx context.Context, q tx.Queryer, id ids.UUID, retention d.Retention, now time.Time) (Resolved, bool, error) {
	if !retention.Valid() || now.IsZero() {
		return Resolved{}, false, d.ErrInvalid
	}
	attempt, found, err := s.Store.ReadAttemptTx(ctx, q, id)
	if err != nil || !found || !retention.Retains(attempt, now) {
		return Resolved{}, false, err
	}
	resolved, err := s.loadTx(ctx, q, attempt)
	return resolved, err == nil, err
}

// ResolutionTx reads one attempt's persisted resolution without requiring the
// attempt to be terminal, so a mode can score a round that is still
// RESOLUTION_READY (the tournament retirement prefix check). found is false
// when the attempt has no resolution yet.
func (s Service) ResolutionTx(ctx context.Context, q tx.Queryer, id ids.UUID) (Resolved, bool, error) {
	attempt, found, err := s.Store.ReadAttemptTx(ctx, q, id)
	if err != nil || !found || attempt.ResolutionHash == "" {
		return Resolved{}, false, err
	}
	resolved, err := s.loadTx(ctx, q, attempt)
	if err != nil {
		return Resolved{}, false, err
	}
	return resolved, true, nil
}

// AttemptTx reads one attempt so its owning mode can decide closure.
func (s Service) AttemptTx(ctx context.Context, q tx.Queryer, id ids.UUID) (d.Attempt, bool, error) {
	return s.Store.ReadAttemptTx(ctx, q, id)
}

// MaxPendingRoomAttempts bounds one reconciler tick's completion scan; the
// generation reconciler caps a whole provider at MaxReconcileBatch.
const MaxPendingRoomAttempts = 64

// PendingRoomAttempts reads the room attempts of one mode whose client job no
// longer belongs to a client: declined, expired, or issued past its deadline.
// A mode reconciler resolves them through plain Resolve (SERVER fallback) and
// settles the frozen roster outside room membership (A-270).
func (s Service) PendingRoomAttempts(ctx context.Context, q tx.Queryer, domainKind string, now time.Time, limit int) ([]d.Attempt, error) {
	identifiers, err := s.Store.PendingRoomAttemptIDsTx(ctx, q, domainKind, now, limit)
	if err != nil {
		return nil, err
	}
	out := make([]d.Attempt, 0, len(identifiers))
	for _, identifier := range identifiers {
		attempt, found, err := s.Store.ReadAttemptTx(ctx, q, identifier)
		if err != nil {
			return nil, err
		}
		if found {
			out = append(out, attempt)
		}
	}
	return out, nil
}

// CurrentAttempt is a locator's attempt with the frozen START facts its mode
// credits at RESULT: the formation the START froze and, on Attempt, the
// generation the board was frozen under and the start time.
type CurrentAttempt struct {
	Attempt   d.Attempt
	Formation []int64
}

// CurrentAttemptTx returns the locator's open attempt, else its newest terminal
// one, for a mode's START/RESULT bookkeeping. found is false when the locator
// never had an attempt.
func (s Service) CurrentAttemptTx(ctx context.Context, q tx.Queryer, locator d.Locator) (CurrentAttempt, bool, error) {
	attempt, found, err := s.Store.CurrentAttemptTx(ctx, q, locator)
	if err != nil || !found {
		return CurrentAttempt{}, false, err
	}
	raw, err := s.Store.ReadSnapshotTx(ctx, q, attempt.SnapshotHash)
	if err != nil {
		return CurrentAttempt{}, false, err
	}
	snapshot, err := d.DecodeSnapshot(raw, attempt.SnapshotHash)
	if err != nil {
		return CurrentAttempt{}, false, err
	}
	return CurrentAttempt{Attempt: attempt, Formation: snapshot.Battle.Formation}, true, nil
}
