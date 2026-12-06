package guildcore

import (
	"context"
	"errors"
	"time"

	"gxb.local/backend/v2/internal/domain/guild"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/tx"
)

var (
	ErrActivityPointsOutOfRange    = errors.New("guild activity points outside the stock cap")
	ErrActivityPointsBelowUnfolded = errors.New("guild activity points below what members already earned")
	ErrActivityPointsStale         = errors.New("guild activity points revision is stale")
)

// StaleActivityPointsError carries the guild's current state version.
type StaleActivityPointsError struct{ Current int64 }

func (err *StaleActivityPointsError) Error() string        { return ErrActivityPointsStale.Error() }
func (err *StaleActivityPointsError) Is(target error) bool { return target == ErrActivityPointsStale }

// ActivityPointsResult is guild.set_points' reply.
type ActivityPointsResult struct {
	GuildID        int64 `json:"guild_id"`
	Points         int64 `json:"points"`
	PreviousPoints int64 `json:"previous_points"`
	Revision       int64 `json:"revision"`
}

// SetActivityPointsTx is M7: the operator sets the guild's activity points to
// the value the client shows (huoyue). The single honest target is the guild's
// stored vitality balance (guilds.vitality); everything else the client adds is
// member activity that has not been folded yet. Setting below that unfolded
// amount is refused instead of silently displaying a larger number. It runs
// inside the operator bus transaction and appends the guild's own audit row.
func (s Service) SetActivityPointsTx(ctx context.Context, transaction tx.Tx, guildID int64, points int64, expectedRevision *int64, at time.Time, operationID ids.UUID) (ActivityPointsResult, error) {
	if s.Store == nil || s.Policy.Revision == "" || transaction == nil || guildID <= 0 || at.IsZero() {
		return ActivityPointsResult{}, ErrInvalidGuildPolicyInput
	}
	gid := guild.ID(guildID)
	if points < 0 || points > guild.ActivityGuildCap {
		return ActivityPointsResult{}, ErrActivityPointsOutOfRange
	}
	g, found, err := s.Store.LockGuildTx(ctx, transaction, gid)
	if err != nil {
		return ActivityPointsResult{}, err
	}
	if !found {
		return ActivityPointsResult{}, ErrGuildNotFound
	}
	if g.RetiredAt != nil {
		return ActivityPointsResult{}, ErrGuildRetired
	}
	if expectedRevision != nil && *expectedRevision != g.StateVersion {
		return ActivityPointsResult{}, &StaleActivityPointsError{Current: g.StateVersion}
	}
	unfolded, err := s.Store.ReadUnfoldedActivityTx(ctx, transaction, gid)
	if err != nil {
		return ActivityPointsResult{}, err
	}
	if points < unfolded {
		return ActivityPointsResult{}, ErrActivityPointsBelowUnfolded
	}
	previous := guild.ActivityBalance(g.Vitality, unfolded)
	oldVersion := g.StateVersion
	g.Vitality = points - unfolded
	g.StateVersion++
	g.UpdatedAt = at.UTC()
	if err = s.Store.SaveGuildTx(ctx, transaction, g, oldVersion); err != nil {
		return ActivityPointsResult{}, err
	}
	if err = s.Store.AppendAuditTx(ctx, transaction, gid, "OPERATOR_SET_POINTS", identity.PlayerID(0), identity.PlayerID(0), at.UTC(), s.Policy.Revision, operationID, "{}"); err != nil {
		return ActivityPointsResult{}, err
	}
	return ActivityPointsResult{GuildID: int64(gid), Points: points, PreviousPoints: previous, Revision: g.StateVersion}, nil
}
