package operator

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"time"

	"gxb.local/backend/v2/internal/application/guildcore"
	"gxb.local/backend/v2/internal/domain/guild"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const (
	CodeGuildNotFound          = "OPERATOR_GUILD_NOT_FOUND"
	CodeGuildPointsRange       = "OPERATOR_GUILD_POINTS_RANGE"
	CodeGuildPointsBelowEarned = "OPERATOR_GUILD_POINTS_BELOW_EARNED"
	CodeGuildRetired           = "OPERATOR_GUILD_RETIRED"
)

// GuildActivityPointsSetter is the guild owner's M7 write port. It runs in the
// operator bus transaction.
type GuildActivityPointsSetter interface {
	SetActivityPointsTx(context.Context, tx.Tx, int64, int64, *int64, time.Time, ids.UUID) (guildcore.ActivityPointsResult, error)
}

type guildPointsPayload struct {
	GuildID int64 `json:"guild_id"`
	Points  int64 `json:"points"`
}

// GuildSetPointsHandler is M7: it edits the activity points the guild window
// shows. The owner validates the target and writes the guild audit row.
func GuildSetPointsHandler(setter GuildActivityPointsSetter) Handler {
	return func(ctx context.Context, scope tx.Scope, command Command) (any, error) {
		if setter == nil || scope.Tx == nil {
			return nil, ErrUnavailable
		}
		var payload guildPointsPayload
		decoder := json.NewDecoder(bytes.NewReader(command.Payload))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&payload); err != nil {
			return nil, Refuse(CodePayloadInvalid, "the payload must be {guild_id, points}", nil)
		}
		if payload.GuildID <= 0 {
			return nil, Refuse(CodePayloadInvalid, "guild_id must be a positive id", nil)
		}
		if payload.Points < 0 || payload.Points > guild.ActivityGuildCap {
			return nil, Refuse(CodeGuildPointsRange, "points must be between 0 and 280000", nil)
		}
		result, err := setter.SetActivityPointsTx(ctx, scope.Tx, payload.GuildID, payload.Points, command.Envelope.ExpectedRevision, scope.Operation.StartedAt.UTC(), scope.Operation.ID)
		if err == nil {
			return result, nil
		}
		switch {
		case errors.Is(err, guildcore.ErrGuildNotFound):
			return nil, Refuse(CodeGuildNotFound, "guild_id does not name a live guild", nil)
		case errors.Is(err, guildcore.ErrGuildRetired):
			return nil, Refuse(CodeGuildRetired, "the guild is retired", nil)
		case errors.Is(err, guildcore.ErrActivityPointsOutOfRange):
			return nil, Refuse(CodeGuildPointsRange, "points must be between 0 and 280000", nil)
		case errors.Is(err, guildcore.ErrActivityPointsBelowUnfolded):
			return nil, Refuse(CodeGuildPointsBelowEarned, "points are below what members already earned this period; wait for the fold or choose a higher value", nil)
		case errors.Is(err, guildcore.ErrActivityPointsStale):
			var stale *guildcore.StaleActivityPointsError
			if errors.As(err, &stale) {
				return nil, StaleRevision(stale.Current)
			}
			return nil, Refuse(CodeRevisionStale, "the state changed since it was read", nil)
		default:
			return nil, err
		}
	}
}
