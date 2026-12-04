package i4store

import (
	"context"
	"errors"
	"time"

	"gxb.local/backend/v2/internal/adapters/postgres/kernelstore"
	"gxb.local/backend/v2/internal/application/directorysync"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// ConquerDirectorySource is the Conquer owner's canonical progress read.
type ConquerDirectorySource interface {
	ReadConquerDirectoryTx(context.Context, tx.Queryer, identity.PlayerID) (level, loop int64, found bool, err error)
}

// RestoredDirectoryRebuilder refreshes the I4 directory projection from the
// canonical rows a player restore wrote. It runs in the restore transaction,
// after the player root lock every directory writer takes.
type RestoredDirectoryRebuilder struct {
	Canonical directorysync.CanonicalSource
	Conquer   ConquerDirectorySource
}

const rebuildDirectoryProfile = `
INSERT INTO player_directory_profiles(
  player_id,name,lev,vip,avatar_id,avatar_frame_id,conquer_lev,conquer_loop_id,state_version,created_at,updated_at)
SELECT p.player_id,$2,$3,0,$4,$5,0,1,1,p.created_at,$6
FROM players p WHERE p.player_id=$1
ON CONFLICT(player_id) DO UPDATE SET
  name=EXCLUDED.name,
  lev=EXCLUDED.lev,
  avatar_id=EXCLUDED.avatar_id,
  avatar_frame_id=EXCLUDED.avatar_frame_id,
  conquer_lev=0,
  conquer_loop_id=1,
  state_version=player_directory_profiles.state_version+1,
  updated_at=EXCLUDED.updated_at`

const rebuildDirectoryConquer = `
UPDATE player_directory_profiles
SET conquer_lev=$2,conquer_loop_id=$3,state_version=state_version+1,updated_at=$4
WHERE player_id=$1`

func (rebuilder RestoredDirectoryRebuilder) RebuildPlayerDirectoryTx(ctx context.Context, transaction tx.Tx, playerID int64, at time.Time) error {
	if transaction == nil || playerID <= 0 || at.IsZero() {
		return errors.New("invalid restored directory rebuild")
	}
	if rebuilder.Canonical == nil || rebuilder.Conquer == nil {
		return errors.New("restored directory rebuild requires canonical profile and conquer sources")
	}
	pid := identity.PlayerID(playerID)
	canonical, err := rebuilder.Canonical.ReadCanonicalDirectoryTx(ctx, transaction, pid)
	if err != nil && !errors.Is(err, kernelstore.ErrNoRows) {
		return err
	}
	if err == nil {
		if err := canonical.Validate(); err != nil {
			return err
		}
		if _, err := transaction.Exec(ctx, rebuildDirectoryProfile, playerID, canonical.Name, canonical.Level, canonical.AvatarID, canonical.AvatarFrameID, at.UTC()); err != nil {
			return err
		}
	}
	level, loop, found, err := rebuilder.Conquer.ReadConquerDirectoryTx(ctx, transaction, pid)
	if err != nil {
		return err
	}
	if !found {
		return nil
	}
	if level < 0 || loop < 1 {
		return errors.New("invalid restored conquer directory projection")
	}
	_, err = transaction.Exec(ctx, rebuildDirectoryConquer, playerID, level, loop, at.UTC())
	return err
}
