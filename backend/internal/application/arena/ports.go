// Package arena composes the Arena owner (C5D_ARENA_SEASON_MODE_V1): entry,
// defense, matching, START/FIGHT/STOP through the Combat foundation, terminal
// star/point settlement, missions, exchanges, season settlement mail and
// history facts. Combat, I5, Achievement, Character, Guild and identity keep
// their ownership behind these ports.
package arena

import (
	"context"
	"time"

	ca "gxb.local/backend/v2/internal/application/characterasset"
	"gxb.local/backend/v2/internal/application/combat"
	gen "gxb.local/backend/v2/internal/application/generation"
	"gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/application/playerdirectory"
	"gxb.local/backend/v2/internal/application/playerroot"
	"gxb.local/backend/v2/internal/application/socialrelation"
	d "gxb.local/backend/v2/internal/domain/arena"
	"gxb.local/backend/v2/internal/domain/character"
	cd "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/guild"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/mail"
	"gxb.local/backend/v2/internal/domain/objective"
	"gxb.local/backend/v2/internal/domain/player"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/receipt"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type Store interface {
	ReadFriendInvitationTx(context.Context, tx.Queryer, ids.UUID, bool) (d.FriendInvitation, bool, error)
	LatestFriendInvitationTx(context.Context, tx.Queryer, identity.PlayerID, identity.PlayerID) (d.FriendInvitation, bool, error)
	PendingFriendInvitationsForPlayersTx(context.Context, tx.Queryer, identity.PlayerID, identity.PlayerID) ([]d.FriendInvitation, error)
	FriendFightBusyTx(context.Context, tx.Queryer, identity.PlayerID, time.Time, ids.UUID) (bool, error)
	DueFriendInvitationsTx(context.Context, tx.Queryer, time.Time, int) ([]ids.UUID, error)
	SaveFriendInvitationTx(context.Context, tx.Tx, d.FriendInvitation, int64) error

	SettledTournamentsTx(context.Context, tx.Queryer, identity.PlayerID) ([]d.TournamentPeriod, error)
	WakeTournamentRoomTx(context.Context, tx.Tx, ids.UUID) error
	ReadCasualSessionTx(context.Context, tx.Queryer, int64, bool) (d.CasualSession, bool, error)
	SaveCasualSessionTx(context.Context, tx.Tx, d.CasualSession, int64) error
	PendingCasualSessionsTx(context.Context, tx.Queryer, time.Time, int) ([]int64, error)
	PendingTournamentsTx(context.Context, tx.Queryer, int) ([]int64, error)
	PreviousSeasonRanksTx(context.Context, tx.Queryer, int64) ([]d.TournamentEnrollment, error)
	ReadTournamentTx(context.Context, tx.Queryer, int64, bool) (d.TournamentPeriod, bool, error)
	SaveTournamentTx(context.Context, tx.Tx, d.TournamentPeriod, int64) error
	ReadTournamentRoomTx(context.Context, tx.Queryer, ids.UUID, bool) (d.TournamentRoom, bool, error)
	SaveTournamentRoomTx(context.Context, tx.Tx, d.TournamentRoom, int64) error
	TournamentRoomsTx(context.Context, tx.Queryer, int64, identity.PlayerID, bool) ([]d.TournamentRoom, error)
	DueTournamentRoomsTx(context.Context, tx.Queryer, time.Time, int) ([]ids.UUID, error)
	ActiveCasualEntryTx(context.Context, tx.Queryer, identity.PlayerID) (d.CasualEntry, bool, error)
	WaitingCasualEntriesTx(context.Context, tx.Queryer, int64) ([]d.CasualEntry, error)
	SaveCasualEntryTx(context.Context, tx.Tx, d.CasualEntry, int64) error
	CasualStandingsTx(context.Context, tx.Queryer, int64) ([]d.CasualStanding, error)
	AddCasualResultTx(context.Context, tx.Tx, int64, identity.PlayerID, bool, time.Time) error
	ReadCompetitionTx(context.Context, tx.Queryer, bool) (d.Competition, bool, error)
	CreateCompetitionTx(context.Context, tx.Tx, d.Competition) error
	SaveCompetitionTx(context.Context, tx.Tx, d.Competition, int64) error
	ReadPlayerTx(context.Context, tx.Queryer, identity.PlayerID, bool) (d.Player, bool, error)
	InsertPlayerTx(context.Context, tx.Tx, d.Player, string) error
	SavePlayerTx(context.Context, tx.Tx, d.Player, int64) error
	StandingsTx(context.Context, tx.Queryer, int64) ([]d.Standing, error)
	ReadMatchTx(context.Context, tx.Queryer, ids.UUID, bool) (d.Match, bool, error)
	LatestMatchTx(context.Context, tx.Queryer, identity.PlayerID) (d.Match, bool, error)
	SettledMatchByFingerprintTx(context.Context, tx.Queryer, identity.PlayerID, string) (d.Match, bool, error)
	OpenMatchesTx(context.Context, tx.Queryer, time.Time, int) ([]ids.UUID, error)
	InsertMatchTx(context.Context, tx.Tx, d.Match) error
	SaveMatchTx(context.Context, tx.Tx, d.Match, int64) error
	InsertRecordTx(context.Context, tx.Tx, d.Record, int64) error
	RecordsTx(context.Context, tx.Queryer, identity.PlayerID) ([]d.Record, error)
	RetainedAttemptTx(context.Context, tx.Queryer, ids.UUID) (bool, error)
	AddUsageTx(context.Context, tx.Tx, identity.PlayerID, int64, []cd.PartnerUse) error
	UsageTx(context.Context, tx.Queryer, identity.PlayerID, int64) ([]d.Usage, error)
	InsertSettlementTx(context.Context, tx.Tx, d.Settlement) error
	ChampionSettlementsTx(context.Context, tx.Queryer, identity.PlayerID) ([]d.ChampionSettlement, error)
}

type Content interface {
	ActiveRevision(context.Context, tx.Queryer) (string, error)
	ArenaCatalogTx(context.Context, tx.Queryer, string) (d.Catalog, error)
	ArenaTemplatesTx(context.Context, tx.Queryer, string) (d.Templates, error)
	ReadPlayerDisplayCatalogTx(context.Context, tx.Queryer, string) (player.DisplayCatalog, error)
}

type Fence interface {
	FenceActorTx(context.Context, tx.Tx, identity.ActorContext, time.Time) error
}

type Mail interface {
	DeliverTx(context.Context, tx.Tx, i5.SettlementMailRequest) (mail.Record, bool, error)
}

type Grants interface {
	SettleGrantTx(context.Context, tx.Tx, identity.ActorContext, grant.Plan, operation.Context, i5.GrantTxOptions) (i5.GrantResult, error)
}

type Values interface {
	ReadScalarTx(context.Context, tx.Queryer, identity.PlayerID, string) (economy.ScalarBalance, bool, error)
}

// Facts is the objective fact port (I9_MODE_FOUNDATION_V1 MF3); a settled fight is a PVP_FIGHT (task_req 106, D92).
type Facts interface {
	PrepareTx(context.Context, tx.Tx, identity.PlayerID, gen.TimedOperation) (context.Context, error)
	RecordTx(context.Context, tx.Tx, operation.Context, ...objective.Fact) error
}

type Achievements interface {
	ObserveArenaWinStreakTx(context.Context, tx.Tx, identity.PlayerID, string, int64, time.Time) error
}

type Combat interface {
	SnapshotTx(context.Context, tx.Queryer, ids.UUID) (cd.Snapshot, error)
	StartManyTx(context.Context, tx.Tx, ca.CoherentReadScope, []combat.StartRequest) ([]combat.Started, error)
	StartTx(context.Context, tx.Tx, ca.CoherentReadScope, combat.StartRequest) (combat.Started, error)
	ResolveDetached(context.Context, operation.Context, ids.UUID) *combat.Flight
	ResolveDetachedForClientBattle(context.Context, operation.Context, ids.UUID, combat.ClientBattleDecision) (*combat.Flight, error)
	TerminalTx(context.Context, tx.Tx, combat.TerminalRequest) (combat.Settled, error)
	CloseTx(context.Context, tx.Tx, combat.TerminalRequest) (combat.Closed, error)
	ResultTx(context.Context, tx.Queryer, ids.UUID) (combat.Resolved, error)
	ReplayTx(context.Context, tx.Queryer, ids.UUID, cd.Retention, time.Time) (combat.Resolved, bool, error)
	AttemptTx(context.Context, tx.Queryer, ids.UUID) (cd.Attempt, bool, error)
}

// Roster is the existing stock roster composer (MID1 key 49 Heroes, 780 Pets).
type Roster interface {
	OverlayMID1(context.Context, tx.Queryer, identity.ActorContext, bool, time.Time, map[string]any) error
}

type OwnedHeroReader interface {
	ListHeroesTx(context.Context, tx.Queryer, identity.PlayerID) ([]character.Hero, error)
}

type Directory interface {
	ProfileTx(context.Context, tx.Queryer, identity.PlayerID) (playerdirectory.Profile, bool, error)
}

type Guilds interface {
	ReadMembershipTx(context.Context, tx.Queryer, identity.PlayerID) (guild.Membership, bool, error)
	ReadGuildTx(context.Context, tx.Queryer, guild.ID) (guild.Guild, bool, error)
}

type Servers interface {
	ServerNameTx(context.Context, tx.Queryer, identity.LogicalServerID) (string, error)
}

// BattleCounts is the Girls Log producer port (I9_11_GIRLS_LOG_V1 G2): one
// settled battle raises the player's per-hero battle counts.
type BattleCounts interface {
	ObserveBattleTx(context.Context, tx.Tx, identity.PlayerID, []int64, time.Time) error
}

// PartnerMissions is the Library producer port (I9_12_CARRY_V1 R7): a settled
// friend fight or ranked kill advances one partner mission row.
type PartnerMissions interface {
	ObservePartnerMissionTx(context.Context, tx.Tx, identity.PlayerID, int64, int64, time.Time) error
}

type Service struct {
	Players      playerroot.TxLocker
	Friendships  socialrelation.FriendFightPrivacyReader
	Timed        gen.TimedRunner
	Fresh        tx.Queryer
	Store        Store
	Content      Content
	Fence        Fence
	Costs        i5.TxMaterialCostDebiter
	Grants       Grants
	Values       Values
	Mail         Mail
	Achievements Achievements
	Facts        Facts
	Combat       Combat
	Heroes       Roster
	Pets         Roster
	OwnedHeroes  OwnedHeroReader
	Directory    Directory
	Guilds       Guilds
	Servers      Servers
	Receipts     receipt.Store
	ReceiptRead  receipt.Reader
	BattleCounts BattleCounts

	PartnerMissions PartnerMissions
}

func (s Service) ready() bool {
	return s.Timed.Runner.DB != nil && s.Timed.Binder.Time != nil && s.Fresh != nil && s.Store != nil && s.Content != nil && s.Fence != nil && s.Costs != nil && s.Grants != nil &&
		s.Values != nil && s.Mail != nil && s.Achievements != nil && s.Facts != nil && s.Combat != nil && s.Heroes != nil && s.Pets != nil && s.OwnedHeroes != nil && s.Directory != nil && s.Guilds != nil && s.Servers != nil &&
		s.Receipts != nil && s.ReceiptRead != nil && s.BattleCounts != nil && s.PartnerMissions != nil
}
