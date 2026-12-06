package worldboss

import (
	"context"
	"sort"
	"time"

	d "gxb.local/backend/v2/internal/domain/worldboss"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// SetCycleTx writes the operator's cycle choice to the occurrence rows. It runs
// inside the operator bus transaction and locks servers in ascending order.
// Changing the boss starts a new generation so rankings never mix two bosses'
// damage under one board.
func (s Mode) SetCycleTx(ctx context.Context, transaction tx.Tx, serverIDs []int64, mode string, bossIDs []int64, at time.Time) ([]d.CycleChange, error) {
	if s.Store == nil || transaction == nil || at.IsZero() || len(serverIDs) == 0 {
		return nil, d.ErrInvalid
	}
	switch mode {
	case d.CycleDefault, d.CycleCurrentBoss, d.FixedCycleMode:
	default:
		return nil, d.ErrInvalid
	}
	if mode == d.CycleCurrentBoss && (len(bossIDs) != 1 || !d.ValidCycle(bossIDs)) {
		return nil, d.ErrInvalid
	}
	if mode == d.FixedCycleMode && !d.ValidCycle(bossIDs) {
		return nil, d.ErrInvalid
	}
	if mode == d.CycleDefault && len(bossIDs) != 0 {
		return nil, d.ErrInvalid
	}
	ordered := append([]int64(nil), serverIDs...)
	sort.Slice(ordered, func(left, right int) bool { return ordered[left] < ordered[right] })
	changes := make([]d.CycleChange, 0, len(ordered))
	for index, serverID := range ordered {
		if serverID <= 0 || index > 0 && ordered[index-1] == serverID {
			return nil, d.ErrInvalid
		}
		occurrence, err := s.Store.LockOccurrenceTx(ctx, transaction, serverID, at)
		if err != nil {
			return nil, err
		}
		previous := occurrence.CurrentBoss
		occurrence.Generation++
		occurrence.Courage = 0
		switch mode {
		case d.CycleCurrentBoss:
			occurrence.CycleMode = ""
			occurrence.CycleBossIDs = nil
			occurrence.CurrentBoss = bossIDs[0]
		case d.FixedCycleMode:
			occurrence.CycleMode = d.FixedCycleMode
			occurrence.CycleBossIDs = append([]int64(nil), bossIDs...)
			occurrence.CurrentBoss = bossIDs[0]
		default:
			occurrence.CycleMode = ""
			occurrence.CycleBossIDs = nil
			occurrence.CurrentBoss = d.FirstBossID
		}
		if err = s.Store.SaveOccurrenceTx(ctx, transaction, occurrence, at); err != nil {
			return nil, err
		}
		changes = append(changes, d.CycleChange{ServerID: serverID, Mode: mode, BossIDs: append([]int64(nil), bossIDs...), PreviousBoss: previous, CurrentBoss: occurrence.CurrentBoss})
	}
	return changes, nil
}
