//go:build postgres

// gxb-benchseed seeds one settled, server-resolved battle per client-capable
// mode into a test server so the phone bench has a sample to replay. It never
// writes combat_attempts by hand: every row comes from Combat START, Resolve
// and TerminalTx. There is no protocol bot; the stored route must be SERVER.
package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"
	"time"

	"gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/combatstore"
	"gxb.local/backend/v2/internal/adapters/postgres/contentstore"
	ca "gxb.local/backend/v2/internal/application/characterasset"
	appcombat "gxb.local/backend/v2/internal/application/combat"
	"gxb.local/backend/v2/internal/composition/combatcore"
	d "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/clock"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/policy"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// DefaultModes are the client-capable modes the phone bench had no sample for.
var DefaultModes = []string{
	"CHAMPIONS_LEAGUE", "WORKPLACE", "MEMOIR_PLAYER", "EVENT_CENTRE_BOARD",
	"ADVENTURE_PVP", "ADVENTURE_COOP", "ILLUSION_TEAM", "OCCULT_TEAM",
}

// Config is the tool's one run. The native test builds the same config.
type Config struct {
	Server int64
	Modes  []string
	Count  int
}

// ModeResult is the single line printed for one requested mode.
type ModeResult struct {
	Mode      string
	AttemptID string
	State     string
	Reason    string
}

func (result ModeResult) String() string {
	if result.Reason != "" {
		return fmt.Sprintf("%s - - %s", result.Mode, result.Reason)
	}
	return fmt.Sprintf("%s %s %s", result.Mode, result.AttemptID, result.State)
}

func main() {
	server := flag.Int64("server", 1, "logical server to freeze attempt scopes on")
	modes := flag.String("modes", strings.Join(DefaultModes, ","), "comma-separated mode keys")
	count := flag.Int("count", 1, "settled battles per mode")
	flag.Parse()

	dsn := os.Getenv("GXB_BENCHSEED_DSN")
	if dsn == "" {
		log.Fatal("GXB_BENCHSEED_DSN is required")
	}
	ctx := context.Background()
	pool, err := postgres.Open(ctx, dsn, postgres.PoolSettings{MaxConns: 4, MaxConnLifetime: 30 * time.Minute, MaxConnIdleTime: 5 * time.Minute, HealthCheckPeriod: 30 * time.Second, ApplicationName: "gxb-benchseed"})
	if err != nil {
		log.Fatalf("open: %v", err)
	}
	defer pool.Close()
	if err = pool.Ping(ctx); err != nil {
		log.Fatalf("ping: %v", err)
	}

	selected := make([]string, 0, len(*modes))
	for _, raw := range strings.Split(*modes, ",") {
		mode := strings.TrimSpace(raw)
		if mode != "" {
			selected = append(selected, mode)
		}
	}
	results, runErr := Run(ctx, pool, Config{Server: *server, Modes: selected, Count: *count})
	for _, result := range results {
		fmt.Println(result.String())
	}
	if runErr != nil {
		log.Printf("benchseed: %v", runErr)
	}
	failed := runErr != nil
	for _, result := range results {
		if result.Reason != "" {
			failed = true
		}
	}
	if failed {
		os.Exit(1)
	}
}

// benchKeys is the entropy ring when no production ring is configured. A test
// server needs a deterministic key; a deployed server uses its own env ring.
func benchKeys() (appcombat.Keys, error) {
	sum := sha256.Sum256([]byte("gxb-benchseed-test-key-v1"))
	return combatcore.Keys("benchseed-v1", hex.EncodeToString(sum[:]))
}

// benchService composes the combat core the same way gxb-api does: the same
// corpus, key ring, worker limits, store and content adapter. Only the owner
// read ports are omitted: bench battles use TEMPLATE actors and so read no
// player-owned facets.
func benchService(pool *postgres.Pool, runner tx.Runner) (appcombat.Service, func(), error) {
	corpus, err := combatcore.Corpus()
	if err != nil {
		return appcombat.Service{}, nil, err
	}
	keys, err := benchKeys()
	if err != nil {
		return appcombat.Service{}, nil, err
	}
	binary, err := combatcore.Binary()
	if err != nil {
		return appcombat.Service{}, nil, err
	}
	limits := combatcore.Limits(corpus, binary)
	worker := combatcore.NewWorker(limits, 1, 5*time.Second, 0)
	content := contentstore.Store{Queryer: pool}
	service := appcombat.Service{Rules: corpus, Keys: keys, Worker: worker, Store: combatstore.Store{}, Content: content, Runner: runner, Fresh: pool,
		Routes: combatstore.Store{}, Devices: appcombat.NewDeviceFailureCache(clock.System{}), Prepare: worker}
	return service, worker.Close, nil
}

// Run composes the production combat path and seeds every requested mode.
func Run(ctx context.Context, pool *postgres.Pool, cfg Config) ([]ModeResult, error) {
	if cfg.Server <= 0 {
		return nil, fmt.Errorf("--server must be positive")
	}
	if cfg.Count < 1 || cfg.Count > d.BenchMaxPerMode {
		return nil, fmt.Errorf("--count must be between 1 and %d", d.BenchMaxPerMode)
	}
	runner := tx.Runner{DB: pool}
	service, closeWorker, err := benchService(pool, runner)
	if err != nil {
		return nil, err
	}
	defer closeWorker()
	revision, err := activeRevision(ctx, pool)
	if err != nil {
		return nil, err
	}
	content := contentstore.Store{Queryer: pool}
	results := make([]ModeResult, 0, len(cfg.Modes))
	for _, raw := range cfg.Modes {
		key := d.ModeKey(strings.TrimSpace(raw))
		results = append(results, seedMode(ctx, pool, service, runner, revision, content, cfg, key))
	}
	return results, nil
}

func activeRevision(ctx context.Context, pool *postgres.Pool) (string, error) {
	var revision string
	if err := pool.Raw().QueryRow(ctx, "SELECT revision_id FROM gxb_content_activation WHERE slot='content'").Scan(&revision); err != nil {
		return "", fmt.Errorf("content-deployed database required: %w", err)
	}
	return revision, nil
}

// checkRoute is the bench's no-job fence: only an explicit SERVER document is
// admitted. AUTO is refused too: gxb-api resolves it from process-local sample
// rings that this separate process cannot read, so an empty-ring SERVER answer
// would not prove the mode is actually routed to the server.
func checkRoute(tuning d.RouteTuning, key d.ModeKey) error {
	document := d.DocumentRoute(tuning, key)
	if document != d.RouteServer {
		return fmt.Errorf("refused: route is %s, not explicitly SERVER; benchseed never issues a client job", document)
	}
	effective := d.EffectiveRoute(tuning, key, d.RouteSampleSnapshot{Now: time.Now().UTC()})
	if effective != d.RouteServer {
		return fmt.Errorf("refused: effective route is %s, not explicitly SERVER", effective)
	}
	return nil
}

// seedMode applies the route fence before touching an attempt: a mode whose
// stored document resolves to CLIENT must be refused, because this tool has no
// client engine to upload a job.
func seedMode(ctx context.Context, pool *postgres.Pool, service appcombat.Service, runner tx.Runner, revision string, content contentstore.Store, cfg Config, key d.ModeKey) ModeResult {
	result := ModeResult{Mode: string(key)}
	registration, registered := d.LookupMode(key)
	if !registered {
		result.Reason = "unregistered mode"
		return result
	}
	if !registration.Trust.ServerResolution() {
		result.Reason = "mode has no server resolver"
		return result
	}
	stored, found, err := (combatstore.Store{}).RouteTuningCurrentTx(ctx, pool, false)
	if err != nil {
		result.Reason = "route document: " + err.Error()
		return result
	}
	tuning := stored.Tuning
	if !found {
		tuning = d.DefaultRouteTuning()
	}
	if err = checkRoute(tuning, key); err != nil {
		result.Reason = err.Error()
		return result
	}
	for index := 0; index < cfg.Count; index++ {
		actor, err := createActor(ctx, pool, cfg.Server, int64(index+1))
		if err != nil {
			result.Reason = "stand-in actor: " + err.Error()
			return result
		}
		attemptID, state, err := seedBattle(ctx, pool, service, runner, revision, content, cfg.Server, actor, key, registration, index+1)
		if err != nil {
			result.Reason = "battle " + strconv.Itoa(index+1) + ": " + err.Error()
			return result
		}
		result.AttemptID, result.State = attemptID, state
	}
	return result
}

func seedBattle(ctx context.Context, pool *postgres.Pool, service appcombat.Service, runner tx.Runner, revision string, content contentstore.Store, server int64, actor identity.ActorContext, key d.ModeKey, registration d.ModeRegistration, sequence int) (string, string, error) {
	battle, err := representativeBattle(ctx, pool, key, service, content, revision, actor)
	if err != nil {
		return "", "", fmt.Errorf("representative battle: %w", err)
	}
	locator := d.Locator{DomainKind: registration.Family, AuthorityScope: fmt.Sprintf("server:%d", server),
		DomainLocator: fmt.Sprintf("benchseed/%d/%s/%d/%d", server, key, actor.PlayerID, sequence)}
	fingerprint := sha256Hex(locator.DomainLocator + "/v1")
	request := appcombat.StartRequest{Mode: key, Actor: actor, Locator: locator,
		GenerationRef: "benchseed-" + locator.DomainLocator, StartFingerprint: fingerprint, Battle: battle}
	started, err := startBattle(ctx, service, runner, revision, request, pool)
	if err != nil {
		return "", "", err
	}
	attempt := started.Attempt
	resolved, err := service.Resolve(ctx, pinnedOperation(revision), attempt.ID)
	if err != nil {
		return "", "", err
	}
	if resolved.Attempt.State != d.ResolutionReady {
		return "", "", fmt.Errorf("resolve left attempt in %s", resolved.Attempt.State)
	}
	settled, err := settleBattle(ctx, service, runner, revision, request, pool)
	if err != nil {
		return "", "", err
	}
	return settled.Attempt.ID.String(), string(settled.Attempt.State), nil
}

// startBattle witnesses the coherent owner scope inside the same RepeatableRead
// transaction the mode START transaction would open.
func startBattle(ctx context.Context, service appcombat.Service, runner tx.Runner, revision string, request appcombat.StartRequest, db tx.Beginner) (appcombat.Started, error) {
	var started appcombat.Started
	evidence := startEvidence{service: service, queryer: service.Fresh, locator: request.Locator, fingerprint: request.StartFingerprint}
	_, err := runner.Run(ctx, pinnedOperation(revision), seedProfile(), tx.Options{Isolation: tx.RepeatableRead},
		tx.RetryPolicy{MaxAttempts: 3, RetryDefiniteAbort: true}, evidence, func(ctx context.Context, scope tx.Scope) error {
			var at time.Time
			if err := scope.Tx.QueryRow(ctx, "SELECT clock_timestamp()").Scan(&at); err != nil {
				return err
			}
			coherent, err := ca.NewCoherentReadScope(scope, revision, at)
			if err != nil {
				return err
			}
			request.ResultDeadline = at.Add(time.Hour)
			started, err = service.StartTx(ctx, scope.Tx, coherent, request)
			return err
		})
	if err == nil && started.Attempt.ID.IsZero() {
		attempt, found, findErr := service.StartEvidenceTx(ctx, service.Fresh, request.Locator, request.StartFingerprint)
		if findErr != nil || !found {
			return appcombat.Started{}, errors.Join(err, findErr, fmt.Errorf("reconciled START without attempt evidence"))
		}
		started = appcombat.Started{Attempt: attempt}
	}
	return started, err
}

func settleBattle(ctx context.Context, service appcombat.Service, runner tx.Runner, revision string, request appcombat.StartRequest, db tx.Beginner) (appcombat.Settled, error) {
	var settled appcombat.Settled
	var at time.Time
	_, err := runner.Run(ctx, pinnedOperation(revision), seedProfile(), tx.Options{Isolation: tx.RepeatableRead},
		tx.RetryPolicy{MaxAttempts: 3, RetryDefiniteAbort: true}, nil, func(ctx context.Context, scope tx.Scope) error {
			if err := scope.Tx.QueryRow(ctx, "SELECT clock_timestamp()").Scan(&at); err != nil {
				return err
			}
			var settleErr error
			settled, settleErr = service.TerminalTx(ctx, scope.Tx, appcombat.TerminalRequest{
				Locator: request.Locator, GenerationRef: request.GenerationRef,
				TerminalKind: "BENCHSEED_SETTLED", SemanticReceiptID: request.GenerationRef + "/terminal", At: at})
			return settleErr
		})
	return settled, err
}

type startEvidence struct {
	service     appcombat.Service
	queryer     tx.Queryer
	locator     d.Locator
	fingerprint string
}

func (evidence startEvidence) Resolve(ctx context.Context, _ tx.ResolutionRequest) (tx.Resolution, error) {
	attempt, found, err := evidence.service.StartEvidenceTx(ctx, evidence.queryer, evidence.locator, evidence.fingerprint)
	if err != nil || !found {
		return tx.Resolution{State: tx.ResolutionUnknown}, err
	}
	return tx.Resolution{State: tx.ResolutionCommitted, Evidence: attempt.ID}, nil
}

func pinnedOperation(revision string) operation.Context {
	set, err := policy.NewSet(policy.Ref{Name: "content", Version: revision})
	if err != nil {
		panic(err)
	}
	built, err := (operation.Factory{Clock: clock.System{}}).New(set)
	if err != nil {
		panic(err)
	}
	return built
}

func seedProfile() tx.Profile {
	return tx.Profile{Name: "gxb-benchseed", AcquireTimeout: 10 * time.Second, LockTimeout: 30 * time.Second,
		StatementTimeout: 30 * time.Second, TransactionTimeout: 60 * time.Second, CleanupTimeout: 5 * time.Second,
		ReconcileTimeout: 30 * time.Second, OperationTimeout: 90 * time.Second}
}

func sha256Hex(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

// templateHero is a source-param actor: the combat service freezes it with no
// owner read, so the stand-in player needs no summoned hero or lineup.
func templateHero(tableID int64) appcombat.Participant {
	params := map[string]any{"player_id": 0, "partner_id": tableID, "table_id": tableID, "star": 3, "lev": 20, "color": 2,
		"skin_ids": map[string]any{}, "current_skin_id": 0, "illusion_skin_id": -1, "spirit_equip": []any{}, "spirit_item": []any{},
		"practice_attr": []any{0, 0, 0}, "equips": []any{0, 0, 0, 0, 0, 0}, "fumos": []any{0, 0, 0, 0, 0, 0}, "skills": []any{1, 1, 1, 1, 1, 1}}
	return appcombat.Participant{Origin: d.Template, Kind: d.HeroActor, Identity: tableID, TemplateParams: params}
}

// createActor is the narrow account/player creation call the native tests use
// (internal/integration/playerdisplay/setup_test.go:playerRoot). There is no
// application command for a stand-in login, so the tool writes only its own
// prefixed rows and never touches another player.
func createActor(ctx context.Context, pool *postgres.Pool, server, sequence int64) (identity.ActorContext, error) {
	account, err := ids.NewUUID()
	if err != nil {
		return identity.ActorContext{}, err
	}
	session, err := ids.NewUUID()
	if err != nil {
		return identity.ActorContext{}, err
	}
	gameplay, err := ids.NewUUID()
	if err != nil {
		return identity.ActorContext{}, err
	}
	transaction, err := pool.Begin(ctx, tx.Options{Isolation: tx.ReadCommitted})
	if err != nil {
		return identity.ActorContext{}, err
	}
	defer transaction.Rollback(ctx)
	if _, err = transaction.Exec(ctx, `INSERT INTO logical_servers(logical_server_id,name,first_opened_at,directory_visible,existing_login_allowed,new_character_allowed,next_player_id,max_player_id,state_version,created_at)
VALUES($1,'gxb-benchseed',clock_timestamp(),true,true,true,$2,$3,1,clock_timestamp()) ON CONFLICT(logical_server_id) DO NOTHING`, server, server*100000+25001, (server+1)*100000-1); err != nil {
		return identity.ActorContext{}, err
	}
	var player int64
	if err = transaction.QueryRow(ctx, `UPDATE logical_servers SET next_player_id=next_player_id+1 WHERE logical_server_id=$1 RETURNING next_player_id-1`, server).Scan(&player); err != nil {
		return identity.ActorContext{}, err
	}
	login := fmt.Sprintf("benchseed-%d-%d-%s", server, sequence, account.String())
	rows := []struct {
		statement string
		arguments []any
	}{
		{`INSERT INTO accounts(account_id,account_uid,status,created_at) VALUES($1,$2,'ACTIVE',clock_timestamp())`, []any{account.String(), login}},
		{`INSERT INTO players(player_id,account_id,logical_server_id,created_at,bootstrap_profile_version) VALUES($1,$2,$3,clock_timestamp(),'benchseed')`, []any{player, account.String(), server}},
		// MarchCandidatesTx needs the viewer's canonical directory level to rank
		// the robots; a fresh stand-in has none, so give it the minimum level.
		{`INSERT INTO player_directory_profiles(player_id,name,lev,avatar_id,avatar_frame_id,conquer_lev,conquer_loop_id,state_version,created_at,updated_at)VALUES($1,$2,1,110001001,0,0,1,1,clock_timestamp(),clock_timestamp())`, []any{player, login}},
		{`INSERT INTO account_sessions(session_id,account_id,auth_profile,issued_at,last_activity_at)VALUES($1,$2,'benchseed',clock_timestamp()-interval '1 hour',clock_timestamp()-interval '1 hour')`, []any{session.String(), account.String()}},
		{`INSERT INTO gameplay_contexts(context_id,session_id,account_id,logical_server_id,player_id,context_generation,created_at)VALUES($1,$2,$3,$4,$5,1,clock_timestamp())`, []any{gameplay.String(), session.String(), account.String(), server, player}},
	}
	for _, row := range rows {
		if _, err = transaction.Exec(ctx, row.statement, row.arguments...); err != nil {
			return identity.ActorContext{}, err
		}
	}
	if err = transaction.Commit(ctx); err != nil {
		return identity.ActorContext{}, err
	}
	accountID, err := identity.AccountIDFrom(account)
	if err != nil {
		return identity.ActorContext{}, err
	}
	sessionID, err := identity.SessionIDFrom(session)
	if err != nil {
		return identity.ActorContext{}, err
	}
	contextID, err := identity.ContextIDFrom(gameplay)
	if err != nil {
		return identity.ActorContext{}, err
	}
	return identity.ActorContext{AccountID: accountID, AccountUID: identity.AccountUID(login), SessionID: sessionID, ContextID: contextID,
		LogicalServerID: identity.LogicalServerID(server), PlayerID: identity.PlayerID(player),
		ContextGeneration: 1, SessionLivenessVersion: 1, ContextLivenessVersion: 1}, nil
}
