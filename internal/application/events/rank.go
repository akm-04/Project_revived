package events

import (
	"context"
	"errors"
	"fmt"
	"time"

	"gxb.local/backend/v2/internal/domain/events"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// ErrRankUnavailable is returned when a rank source cannot serve the board a
// ranked settlement asks for (bad policy, server or player, or a row of
// another server).
var ErrRankUnavailable = errors.New("events: ranked settlement unavailable")

// RankedSettlementMailSourceKind is the i5 mail source kind of one ranked
// settlement reward. The source key is RankedSettlementMailKey, so a rerun of
// the settlement mails nothing twice.
const RankedSettlementMailSourceKind = "EVENT_RANK"

// RankEntry is one player's standing on an event's ranking board.
type RankEntry struct {
	PlayerID identity.PlayerID
	Rank     int64
	Score    int64
}

// RankSource is the events owner's read-only ranking port. The events
// application declares it; a ranking adapter implements it, so events never
// imports the ranking owner and never writes its tables.
type RankSource interface {
	TopRanksTx(context.Context, tx.Queryer, string, identity.LogicalServerID, int64) ([]RankEntry, error)
	RankPageTx(context.Context, tx.Queryer, string, identity.LogicalServerID, int64, int64) ([]RankEntry, error)
	MyRankTx(context.Context, tx.Queryer, string, identity.LogicalServerID, identity.PlayerID) (RankEntry, bool, error)
}

// RankedSettler is the optional capability of a MINIGAME child that settles
// rank rewards at occurrence end. settleMinigame pages the ranked recipients
// through it and delivers each one in its own transaction
// (EVENTS_SETTLEMENT_OVERFLOW_V1 ruling 2); a child without it settles as before.
type RankedSettler interface {
	// RankedPageTx returns the eligible recipients ranked after afterRank, in
	// rank order, at most limit. It is a lock-free read.
	RankedPageTx(context.Context, tx.Queryer, events.Occurrence, int64, int64) ([]RankEntry, error)
	// SettleRankedRecipientTx delivers one recipient's rank reward inside its
	// own atomic transaction.
	SettleRankedRecipientTx(context.Context, tx.Tx, events.Occurrence, RankEntry, time.Time) error
}

// RankedSettlementMailKey is the i5 source key of one player's rank reward.
func RankedSettlementMailKey(occurrenceID int64, playerID identity.PlayerID) string {
	return fmt.Sprintf("event:%d:%d:rank", occurrenceID, int64(playerID))
}
