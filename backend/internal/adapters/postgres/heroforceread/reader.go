// Package heroforceread evaluates the canonical public force of the strongest
// owned hero for an events read. It only reads.
package heroforceread

import (
	"context"
	"math"
	"time"

	ca "gxb.local/backend/v2/internal/application/characterasset"
	gen "gxb.local/backend/v2/internal/application/generation"
	"gxb.local/backend/v2/internal/application/heroforce"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/policy"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type Content interface {
	ActiveRevision(context.Context, tx.Queryer) (string, error)
}

// Reader answers the event mission's "highest AP" counter with the canonical
// hero force of the player's strongest owned hero.
type Reader struct {
	Stats   heroforce.Stats
	Content Content
}

func (r Reader) MaxHeroForceTx(ctx context.Context, q tx.Queryer, player identity.PlayerID, revision string, at time.Time, partners []int64) (int64, error) {
	if len(partners) == 0 {
		return 0, nil
	}
	raw, ok := q.(tx.Tx)
	if !ok || r.Stats == nil || !player.Valid() || at.IsZero() {
		return 0, ca.ErrInvalidCoherentReadScope
	}
	if revision == "" {
		if r.Content == nil {
			return 0, ca.ErrInvalidCoherentReadScope
		}
		var err error
		revision, err = r.Content.ActiveRevision(ctx, q)
		if err != nil {
			return 0, err
		}
	}
	policies, err := policy.NewSet(policy.Ref{Name: "content", Version: revision})
	if err != nil {
		return 0, err
	}
	op := operation.Context{ID: ids.UUID{15: 1}, StartedAt: at.UTC(), Policies: policies}
	timed, err := gen.NewTimedOperation(op, at.UTC())
	if err != nil {
		return 0, err
	}
	total, err := heroforce.Best(ctx, 1, gen.TimedScope{Tx: raw, Operation: timed, Attempt: 1, Options: tx.Options{Isolation: tx.RepeatableRead}}, r.Stats, player, revision, at.UTC(), partners)
	if err != nil {
		return 0, err
	}
	value := math.Round(float64(total))
	if math.IsNaN(value) || math.IsInf(value, 0) || value < 0 || value > 100000000000 {
		return 0, ca.ErrInvalidCoherentReadScope
	}
	return int64(value), nil
}
