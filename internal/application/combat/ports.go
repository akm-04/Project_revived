// Package combat composes the Combat owner: START freezes an immutable snapshot
// and durable attempt inside the mode's caller transaction, Resolve runs the
// isolated worker outside locks and persists the resolution once, and
// TerminalTx settles the attempt once inside the mode's terminal transaction.
// Combat never reads mode tables or owns mode rewards, ranks or calendars.
package combat

import (
	"context"
	"fmt"
	"time"

	ca "gxb.local/backend/v2/internal/application/characterasset"
	lib "gxb.local/backend/v2/internal/application/librarylocal"
	"gxb.local/backend/v2/internal/application/publicstats"
	"gxb.local/backend/v2/internal/domain/character"
	d "gxb.local/backend/v2/internal/domain/combat"
	cq "gxb.local/backend/v2/internal/domain/conquerschool"
	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// Rules is the embedded rules corpus (content/combatcorpus.Corpus).
type Rules interface {
	ID() string
	SourceArchiveSHA256() string
	FighterClass(table string, id int64) (class string, present bool, known bool)
	BattleLineup(fightID int64) (waves [][]int64, assistPartners []int64, err error)
}

// Keys is the configured entropy key ring. Retired versions stay readable for
// historical reconstruction; a missing version fails closed.
type Keys interface {
	Current() (version string, key []byte, err error)
	Key(version string) ([]byte, error)
}

type WorkerOutput struct {
	CorpusID       string
	Outcome        d.Outcome
	Report         []byte
	EntropyDraws   uint64
	EntropyReseeds uint64
}

// ErrWorkerSaturated refuses an attempt before any worker ran it
// (I8_WORKER_ADMISSION_V2); the attempt stays untouched and runnable.
var ErrWorkerSaturated = fmt.Errorf("%w: worker admission saturated", d.ErrResolverRetryable)

// Worker resolves one snapshot in an isolated process. Errors wrap
// d.ErrResolverRetryable or d.ErrResolverPermanent; ErrWorkerSaturated means
// no worker ran.
type Worker interface {
	Resolve(ctx context.Context, snapshot []byte, snapshotHash string, root [32]byte) (WorkerOutput, error)
}

type Store interface {
	LockLocatorTx(context.Context, tx.Tx, d.Locator) error
	FindUnresolvedTx(context.Context, tx.Queryer, d.Locator) (d.Attempt, bool, error)
	CurrentAttemptTx(context.Context, tx.Queryer, d.Locator) (d.Attempt, bool, error)
	FindTerminalTx(context.Context, tx.Queryer, d.Locator, string) (d.Attempt, bool, error)
	InsertSnapshotTx(context.Context, tx.Tx, string, []byte) error
	ReadSnapshotTx(context.Context, tx.Queryer, string) ([]byte, error)
	InsertAttemptTx(context.Context, tx.Tx, d.Attempt) error
	ReadAttemptTx(context.Context, tx.Queryer, ids.UUID) (d.Attempt, bool, error)
	LockAttemptTx(context.Context, tx.Tx, ids.UUID) (d.Attempt, error)
	SaveAttemptTx(context.Context, tx.Tx, d.Attempt, int64) error
	InsertResolutionTx(context.Context, tx.Tx, string, d.Resolution, []byte) error
	ReadResolutionTx(context.Context, tx.Queryer, string) (d.Resolution, []byte, error)
	InsertStartPackageTx(context.Context, tx.Tx, d.StartPackage) error
	ReadStartPackageTx(context.Context, tx.Queryer, ids.UUID) (d.StartPackage, bool, error)
	InsertAttestationTx(context.Context, tx.Tx, d.Attestation) error
	ReadAttestationTx(context.Context, tx.Queryer, ids.UUID) (d.Attestation, error)
	InsertMembersTx(context.Context, tx.Tx, ids.UUID, []int64) error
	ReadMembersTx(context.Context, tx.Queryer, ids.UUID) ([]int64, error)
	InsertMemberSettlementTx(context.Context, tx.Tx, d.MemberSettlement) error
	FindMemberSettlementTx(context.Context, tx.Queryer, ids.UUID, int64) (d.MemberSettlement, bool, error)
	InsertClientJobTx(context.Context, tx.Tx, d.ClientJob) error
	ReadClientJobTx(context.Context, tx.Queryer, ids.UUID) (d.ClientJob, bool, error)
	LockClientJobTx(context.Context, tx.Tx, ids.UUID) (d.ClientJob, bool, error)
	TransitionClientJobTx(context.Context, tx.Tx, ids.UUID, d.ClientJobTransition) error
	// NowTx reads the authoritative database clock; client battle deadlines are
	// decided against it, never against a possibly skewed process clock.
	NowTx(context.Context, tx.Queryer) (time.Time, error)
	// PendingRoomAttemptIDsTx lists the room attempts whose client job no
	// longer belongs to a client and still need the server's terminal
	// settlement; the mode reconciler completes them outside room membership.
	PendingRoomAttemptIDsTx(context.Context, tx.Queryer, string, time.Time, int) ([]ids.UUID, error)
}

// Content reports the active revision and its manifest source archive.
type Content interface {
	ActiveRevision(context.Context, tx.Queryer) (string, error)
	SourceArchiveTx(context.Context, tx.Queryer, string) (string, error)
}

// Roster is the existing stock roster composer (MID1 key 49 Heroes, 780 Pets);
// combat reuses its serializers instead of a second owner mapping.
type Roster interface {
	OverlayMID1(context.Context, tx.Queryer, identity.ActorContext, bool, time.Time, map[string]any) error
}

type Stats interface {
	HeroTx(context.Context, ca.CoherentReadScope, character.HeroRef, publicstats.View) (publicstats.Result, error)
	// ScaledHeroTx evaluates the same hero at an overridden level/star/colour
	// for a mode that scales a copied opponent snapshot.
	ScaledHeroTx(context.Context, ca.CoherentReadScope, character.HeroRef, publicstats.View, int64, int64, int64) (publicstats.Result, error)
	// FreezeHeroTx reads one hero's canonical inputs once so a mode can evaluate
	// many scaled candidates without repeating the owner read.
	FreezeHeroTx(context.Context, ca.CoherentReadScope, character.HeroRef, publicstats.View) (*publicstats.FrozenHero, error)
	PetTx(context.Context, ca.CoherentReadScope, character.PetRef, publicstats.View) (publicstats.Result, error)
}

type Collection interface {
	PlayerCollectionInputsTx(context.Context, tx.Queryer, lib.InputScope) (lib.CollectionInputs, error)
}

type Conquer interface {
	FactsTx(context.Context, ca.CoherentReadScope, identity.PlayerID) (cq.Observation, error)
}

type Stacks interface {
	ListStacksTx(context.Context, tx.Queryer, identity.PlayerID) ([]economy.StackState, error)
}

// Loan asks a lending capability for one lender-owned Hero or Pet to fight for
// the borrower in the attempt at Locator (stock rent_player_id/rent_formation,
// rent_pet_player_id/rent_pet_id).
type Loan struct {
	Borrower identity.PlayerID
	Lender   identity.PlayerID
	Kind     d.ActorKind
	Identity int64
	Locator  d.Locator
	// RentalMode is the mode the caller offered the rental under (the client's
	// rent-list campaign_type), never the battle's content type.
	RentalMode int64
	// Held marks a unit the mode already holds on loan (a March run's girl).
	Held bool
}

// Lending is the capability owner of loans. LendTx takes all of a battle's loans,
// the Hero before the Pet, checks each offer, eligibility and cost under its own
// fences and commits the uses in the START transaction, or refuses with
// d.ErrLoanRefused. It returns one provenance per loan, in order. A replayed
// START never calls it.
type Lending interface {
	LendTx(context.Context, tx.Tx, ca.CoherentReadScope, []Loan) ([]d.Provenance, error)
}

// Admission is a START's member roster at its locator, convener first.
type Admission struct {
	Convener identity.PlayerID
	Members  []identity.PlayerID
	Locator  d.Locator
}

// Rooms is the SHARED_ROOM_CORE capability owner of member rosters (I9 binds
// rooms; I8 binds fixtures only). AdmitTx confirms the roster inside the START
// transaction before any member read, or refuses with d.ErrRoomRefused. A
// replayed START never calls it.
type Rooms interface {
	AdmitTx(context.Context, tx.Tx, ca.CoherentReadScope, Admission) error
}

// Inputs are the canonical owner read ports used to freeze owned actors.
type Inputs struct {
	Heroes     Roster
	Pets       Roster
	Stats      Stats
	Awakening  publicstats.Awakening
	Collection Collection
	Conquer    Conquer
	Stacks     Stacks
	// Lending admits BORROWED actors; without it START refuses them.
	Lending Lending
	// Rooms admits a member roster; without it START refuses one.
	Rooms Rooms
}

type Service struct {
	Rules   Rules
	Keys    Keys
	Worker  Worker
	Store   Store
	Content Content
	Inputs  Inputs
	Runner  tx.Runner
	Fresh   tx.Queryer
	// Samples is the process-local AUTO evidence fed by the resolve path; nil
	// records nothing (CLIENT_BATTLE_ROUTE_V3 ruling 4).
	Samples *RouteSamples
	// Modes is the registration lookup START resolves; nil reads the domain
	// registry. A native test flags one mode by returning a copy with
	// ClientCapable set (CLIENT_BATTLE_ROUTE_V3 ruling 9), so the production
	// registry stays unflagged.
	Modes func(d.ModeKey) (d.ModeRegistration, bool)
	// Routes reads combat's own combat_route_tuning document for the issue
	// gate. Nil is the factory SERVER document: only an explicit store can
	// route an attempt to the client.
	Routes RouteTuningStore
	// Devices is the one process-local ruling-6 cache; nil marks no device
	// failing.
	Devices *DeviceFailureCache
	// Prepare rebuilds the prepared input from a frozen snapshot. Nil never
	// issues a job: the request stays SERVER.
	Prepare InputPreparer
	// Bench is the process-local delivery bench the MID 9901 upload path
	// measures. A bench attempt is acknowledged from it and never reaches a
	// combat row, so a harness run cannot settle anything.
	Bench *ClientBenchRuns
}

// InputPreparer rebuilds the canonical transformed resolver input of one
// frozen attempt snapshot (CLIENT_BATTLE_ROUTE_V3 ruling 7). The combat worker
// launcher implements it with the resolver's own input builder.
type InputPreparer interface {
	PrepareInput(d.Snapshot) (d.PreparedInput, error)
}
