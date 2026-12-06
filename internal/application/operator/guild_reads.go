package operator

import (
	"context"

	"gxb.local/backend/v2/internal/application/guildview"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/policy"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// GuildListPageSize is the fixed page the operator GUI advances through; pages
// keep working past the 200 rows a stock guild list caps at.
const GuildListPageSize = 100

// GuildListRow is one guild.list row.
type GuildListRow struct {
	GuildID        int64  `json:"guild_id"`
	Name           string `json:"name"`
	Level          int64  `json:"level"`
	Members        int64  `json:"members"`
	LeaderPlayerID int64  `json:"leader_player_id"`
	LeaderName     string `json:"leader_name"`
	ActivityPoints int64  `json:"activity_points"`
}

// GuildListPage is the guild.list reply.
type GuildListPage struct {
	Guilds   []GuildListRow `json:"guilds"`
	Page     int            `json:"page"`
	PageSize int            `json:"page_size"`
	Total    int64          `json:"total"`
}

// GuildDirectory is the guild owner's bounded operator page read.
type GuildDirectory interface {
	OperatorGuildPageTx(context.Context, tx.Queryer, identity.LogicalServerID, string, int, int) ([]guildview.OperatorGuildRow, int64, error)
}

// GuildLeaderNames is the I4 owner's bounded display-name read.
type GuildLeaderNames interface {
	PlayerNamesTx(context.Context, tx.Queryer, []int64) (map[int64]string, error)
}

// GuildListService answers guild.list in one read-only transaction.
type GuildListService struct {
	Runner     tx.Runner
	Operations operation.Factory
	Guilds     GuildDirectory
	Names      GuildLeaderNames
}

// List reads one page of one server's live guilds.
func (s GuildListService) List(ctx context.Context, server int64, search string, page int) (GuildListPage, error) {
	if s.Guilds == nil || s.Names == nil || s.Runner.DB == nil {
		return GuildListPage{}, ErrUnavailable
	}
	if server <= 0 || page < 1 || page > 1_000_000 {
		return GuildListPage{}, Refuse(CodeReadInvalid, "server must be a positive id and page at least 1", nil)
	}
	current, err := s.Operations.New(policy.Set{})
	if err != nil {
		return GuildListPage{}, err
	}
	offset := (page - 1) * GuildListPageSize
	out := GuildListPage{Guilds: []GuildListRow{}, Page: page, PageSize: GuildListPageSize}
	_, err = s.Runner.Run(ctx, current, readProfile("operator-guild-list-v1"), tx.Options{Isolation: tx.RepeatableRead, ReadOnly: true}, tx.RetryPolicy{MaxAttempts: 1}, nil, func(ctx context.Context, scope tx.Scope) error {
		rows, total, err := s.Guilds.OperatorGuildPageTx(ctx, scope.Tx, identity.LogicalServerID(server), search, offset, GuildListPageSize)
		if err != nil {
			return err
		}
		leaderIDs := make([]int64, 0, len(rows))
		for _, row := range rows {
			if row.Leader > 0 {
				leaderIDs = append(leaderIDs, row.Leader)
			}
		}
		names, err := s.Names.PlayerNamesTx(ctx, scope.Tx, leaderIDs)
		if err != nil {
			return err
		}
		out.Guilds = make([]GuildListRow, 0, len(rows))
		for _, row := range rows {
			out.Guilds = append(out.Guilds, GuildListRow{GuildID: row.GuildID, Name: row.Name, Level: row.Level, Members: row.Members, LeaderPlayerID: row.Leader, LeaderName: names[row.Leader], ActivityPoints: row.ActivityPoints})
		}
		out.Total = total
		return nil
	})
	if err != nil {
		return GuildListPage{}, err
	}
	return out, nil
}
