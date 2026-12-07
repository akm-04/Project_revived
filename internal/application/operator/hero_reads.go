package operator

import (
	"context"

	"gxb.local/backend/v2/internal/application/characterhero"
	"gxb.local/backend/v2/internal/application/playerdirectory"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/policy"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// PlayerHeroes is the player.heroes reply: the picker rows the Heroes card
// edits, already ordered by partner id by the owner read.
type PlayerHeroes struct {
	PlayerID int64                           `json:"player_id"`
	Heroes   []characterhero.OperatorHeroRow `json:"heroes"`
}

// PlayerHeroReader is the CharacterHero-owned bounded roster read.
type PlayerHeroReader interface {
	OperatorHeroesTx(context.Context, tx.Queryer, identity.PlayerID) ([]characterhero.OperatorHeroRow, error)
}

// PlayerHeroReadService answers player.heroes in one read-only transaction.
type PlayerHeroReadService struct {
	Runner     tx.Runner
	Operations operation.Factory
	Directory  playerdirectory.OperatorReader
	Heroes     PlayerHeroReader
}

func (s PlayerHeroReadService) Read(ctx context.Context, playerID int64) (PlayerHeroes, error) {
	if s.Directory == nil || s.Heroes == nil || s.Runner.DB == nil {
		return PlayerHeroes{}, ErrUnavailable
	}
	if playerID <= 0 {
		return PlayerHeroes{}, Refuse(CodeReadInvalid, "player_id must be a positive id", nil)
	}
	var reply PlayerHeroes
	found := false
	current, err := s.Operations.New(policy.Set{})
	if err != nil {
		return PlayerHeroes{}, err
	}
	_, err = s.Runner.Run(ctx, current, readProfile("operator-player-heroes-v1"), tx.Options{Isolation: tx.RepeatableRead, ReadOnly: true}, tx.RetryPolicy{MaxAttempts: 1}, nil, func(ctx context.Context, scope tx.Scope) error {
		if _, exists, readErr := s.Directory.OperatorPlayerTx(ctx, scope.Tx, identity.PlayerID(playerID)); readErr != nil || !exists {
			return readErr
		}
		found = true
		rows, readErr := s.Heroes.OperatorHeroesTx(ctx, scope.Tx, identity.PlayerID(playerID))
		if readErr != nil {
			return readErr
		}
		reply = PlayerHeroes{PlayerID: playerID, Heroes: rows}
		return nil
	})
	if err != nil {
		return PlayerHeroes{}, err
	}
	if !found {
		return PlayerHeroes{}, Refuse(CodePlayerUnknown, "the player does not exist", map[string]int64{"player_id": playerID})
	}
	return reply, nil
}
