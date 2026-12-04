package illusion

import (
	"context"
	"time"

	ca "gxb.local/backend/v2/internal/application/characterasset"
	cb "gxb.local/backend/v2/internal/application/combat"
	gen "gxb.local/backend/v2/internal/application/generation"
	"gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/application/playerdirectory"
	"gxb.local/backend/v2/internal/application/playerroot"
	"gxb.local/backend/v2/internal/application/publicstats"
	"gxb.local/backend/v2/internal/application/roominvite"
	"gxb.local/backend/v2/internal/application/sharedroom"
	"gxb.local/backend/v2/internal/domain/character"
	cd "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/domain/identity"
	d "gxb.local/backend/v2/internal/domain/illusion"
	"gxb.local/backend/v2/internal/domain/mail"
	"gxb.local/backend/v2/internal/domain/objective"
	"gxb.local/backend/v2/internal/domain/player"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/receipt"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// Store owns the illusion occurrence (rank 606) and the rank-605 player row.
type Store interface {
	ReadOccurrenceTx(context.Context, tx.Queryer, int64) (d.Occurrence, bool, error)
	LockOccurrenceTx(context.Context, tx.Tx, int64, time.Time) (d.Occurrence, error)
	SaveOccurrenceTx(context.Context, tx.Tx, d.Occurrence, time.Time) error
	ReadPlayerTx(context.Context, tx.Queryer, identity.PlayerID) (d.Player, bool, error)
	LockPlayerTx(context.Context, tx.Tx, int64, identity.PlayerID, time.Time) (d.Player, error)
	SavePlayerTx(context.Context, tx.Tx, d.Player, time.Time) error
	ReadResultTx(context.Context, tx.Queryer, int64, int64, int64, identity.PlayerID) (d.Result, bool, error)
	LockResultTx(context.Context, tx.Tx, int64, int64, int64, identity.PlayerID, time.Time) (d.Result, error)
	SaveResultTx(context.Context, tx.Tx, int64, int64, int64, d.Result, time.Time) error
	ReadRankTx(context.Context, tx.Queryer, int64, int64, int64) ([]d.Result, error)
	RankOfTx(context.Context, tx.Queryer, int64, int64, identity.PlayerID) (int64, error)
	ListOccurrencesTx(context.Context, tx.Queryer, int64) ([]d.Occurrence, error)
	InsertSettlementTx(context.Context, tx.Tx, ids.UUID, identity.PlayerID, int64, time.Time) error
	ReadSettlementTx(context.Context, tx.Queryer, ids.UUID) (int64, bool, error)
	InsertReportTx(context.Context, tx.Tx, string, int64, int64, int64, string, time.Time) error
	ReadReportTx(context.Context, tx.Queryer, string, int64, time.Time) (string, bool, error)
	PurgeExpiredReportsTx(context.Context, tx.Tx, time.Time, int, int64) (int64, error)
}

type Content interface {
	ActiveRevision(context.Context, tx.Queryer) (string, error)
	IllusionCatalogTx(context.Context, tx.Queryer, string) (d.Catalog, error)
}

type Fence interface {
	FenceActorTx(context.Context, tx.Tx, identity.ActorContext, time.Time) error
}

// Players is the I4 player root lock, rank 315 then the root below it.
type Players interface {
	LockPlayerRootsTx(context.Context, tx.Tx, identity.LogicalServerID, []identity.PlayerID) ([]playerroot.Root, error)
}

// Functions is the F6 function gate; function 43 opens at level 65.
type Functions interface {
	ReadFunctionEligibilityTx(context.Context, tx.Queryer, identity.PlayerID, int64) (player.FunctionEligibility, bool, error)
}

type Directory interface {
	ProfileTx(context.Context, tx.Queryer, identity.PlayerID) (playerdirectory.Profile, bool, error)
}

// Heroes is the stock roster composer (MID1 key 49) used to check ownership.
type Heroes interface {
	OverlayMID1(context.Context, tx.Queryer, identity.ActorContext, bool, time.Time, map[string]any) error
}

type Combat interface {
	StartTx(context.Context, tx.Tx, ca.CoherentReadScope, cb.StartRequest) (cb.Started, error)
	CurrentAttemptTx(context.Context, tx.Queryer, cd.Locator) (cb.CurrentAttempt, bool, error)
	AttestSummaryTx(context.Context, tx.Tx, cb.SummaryRequest) (cb.SummaryAttested, error)
	Resolve(context.Context, operation.Context, ids.UUID) (cb.Resolved, error)
	// ResolveForClientBattle is the room start player's explicit client battle
	// decision (CLIENT_BATTLE_ROUTE_V3 ruling 3); every other caller keeps Resolve.
	ResolveForClientBattle(context.Context, operation.Context, ids.UUID, cb.ClientBattleDecision) (cb.Resolved, error)
	// CompleteRoomAttempts is the bounded due-room scan; a poisoned attempt is
	// logged, counted and skipped so later attempts still complete (A-270).
	CompleteRoomAttempts(context.Context, string, time.Time, int, func(cd.Attempt) error) (int, int, int, error)
	// AttemptMembersTx is the roster START froze, the settlement fan-out's
	// authority even after the room closed (A-270).
	AttemptMembersTx(context.Context, tx.Queryer, ids.UUID) ([]identity.PlayerID, error)
	TerminalTx(context.Context, tx.Tx, cb.TerminalRequest) (cb.Settled, error)
	CloseTx(context.Context, tx.Tx, cb.TerminalRequest) (cb.Closed, error)
	SettleMemberTx(context.Context, tx.Tx, cb.MemberSettleRequest) (cb.MemberSettled, error)
	SnapshotTx(context.Context, tx.Queryer, ids.UUID) (cd.Snapshot, error)
	MonsterWaves(int64) ([][]cb.Participant, error)
}

// Stats exposes the qualified public force the team window displays and the
// per-hero power floor uses.
type Stats interface {
	HeroTx(context.Context, ca.CoherentReadScope, character.HeroRef, publicstats.View) (publicstats.Result, error)
}

type Costs interface {
	DebitMaterialCostTx(context.Context, tx.Tx, identity.PlayerID, i5.MaterialCost, operation.Context) (i5.MaterialDebitResult, error)
}

// Facts is the objective fact port; a finished Fantasy fight is FANTASY.
type Facts interface {
	PrepareTx(context.Context, tx.Tx, identity.PlayerID, gen.TimedOperation) (context.Context, error)
	RecordTx(context.Context, tx.Tx, operation.Context, ...objective.Fact) error
}

// GuildSummary is the read-only guild identity and current roster the guild
// board aggregates.
type GuildSummary struct {
	ID            int64
	Name          string
	Icon          int64
	Description   string
	MinAllowLevel int64
	Members       []identity.PlayerID
}

type Guilds interface {
	GuildSummaries(context.Context, identity.LogicalServerID) ([]GuildSummary, error)
}

// GuildActivity credits a community band's active points to the guild owner in
// the settlement transaction, once per source key, taking no guild lock
// (I9_GUILD_ACTIVITY_V1 C9).
type GuildActivity interface {
	CreditActivityAwardTx(context.Context, tx.Tx, int64, string, int64) error
}

// Mail is the I5 settlement-mail seam; the source key makes one occurrence's
// reward idempotent for every recipient.
type Mail interface {
	DeliverTx(context.Context, tx.Tx, i5.SettlementMailRequest) (mail.Record, bool, error)
}

// Achievements is the I9-11E settlement-attached fact port; it runs inside the
// settlement transaction after the rank list is frozen.
type Achievements interface {
	ObserveFantasyTx(context.Context, tx.Tx, string, identity.PlayerID, int64, int64, int64, int64, time.Time) error
}

// BattleObserver is the Library owner's Girls Log battle-count port
// (I9_11_GIRLS_LOG_V1 G2): one call per first settlement and owned hero.
type BattleObserver interface {
	ObserveBattleTx(context.Context, tx.Tx, identity.PlayerID, []int64, time.Time) error
}

type Mode struct {
	Timed          gen.TimedRunner
	Fresh          tx.Queryer
	Store          Store
	Content        Content
	Fence          Fence
	Players        Players
	Functions      Functions
	Directory      Directory
	Heroes         Heroes
	Pets           Heroes
	Stats          Stats
	Rooms          sharedroom.Service
	RoomStore      sharedroom.Store
	Invites        roominvite.Materializer
	Combat         Combat
	Privileges     i5.PrivilegeSnapshotProvider
	Costs          Costs
	Facts          Facts
	Guilds         Guilds
	GuildActivity  GuildActivity
	Mail           Mail
	Achievements   Achievements
	BattleObserver BattleObserver
	Receipts       receipt.Store
	ReceiptRead    receipt.Reader
	// RetentionDays is the R8 cap (U4) on the owner's report window; zero
	// keeps the owner window alone.
	RetentionDays int
}

func (s Mode) ready() bool {
	return s.Timed.Binder.Time != nil && s.Fresh != nil && s.Store != nil && s.Content != nil && s.Fence != nil && s.Players != nil &&
		s.Functions != nil && s.Directory != nil && s.Heroes != nil && s.Combat != nil && s.Privileges != nil && s.Costs != nil &&
		s.Facts != nil && s.Mail != nil && s.Achievements != nil && s.BattleObserver != nil && s.Receipts != nil && s.ReceiptRead != nil
}

// StartRequest is the stock 1346 request; a mate's pet is never sent by stock.
type StartRequest struct {
	Formation     []int64
	PetID         int64
	RentPlayer    int64
	RentUnit      int64
	RentPetPlayer int64
	RentPetUnit   int64
}

// ResultRequest is the stock 1347 client summary.
type ResultRequest struct {
	Star      int64
	Damage    int64
	CostTime  int64
	PetID     int64
	Formation []int64
}

// Response carries a stock body and whether it answers a duplicate terminal.
type Response struct {
	Body      map[string]any
	Duplicate bool
}

type session struct {
	occurrence d.Occurrence
	player     d.Player
	day        int64
}
