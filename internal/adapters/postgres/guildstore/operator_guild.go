package guildstore

import (
	"context"
	"encoding/json"
	"errors"

	"gxb.local/backend/v2/internal/application/guildview"
	"gxb.local/backend/v2/internal/domain/guild"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// OperatorGuildPageTx reads one bounded page of a server's live guilds in
// guild id order. Search is a case-insensitive substring of the name.
func (s Store) OperatorGuildPageTx(ctx context.Context, q tx.Queryer, server identity.LogicalServerID, search string, offset, limit int) ([]guildview.OperatorGuildRow, int64, error) {
	if q == nil || !server.Valid() || offset < 0 || limit < 1 || limit > 500 {
		return nil, 0, errors.New("invalid operator guild page query")
	}
	var raw string
	err := q.QueryRow(ctx, `SELECT jsonb_build_object(
		'total', (SELECT count(*)::bigint FROM guilds g
			WHERE g.logical_server_id=$1 AND g.retired_at IS NULL AND ($2='' OR strpos(lower(g.name),lower($2))>0)),
		'rows', COALESCE((SELECT jsonb_agg(jsonb_build_object(
			'guild_id',guild_id,'name',name,'level',min_allow_level,'members',members,
			'leader',leader,'activity_points',activity_points) ORDER BY guild_id) FROM (
			SELECT g.guild_id,g.name,g.min_allow_level,
				(SELECT count(*) FROM guild_memberships m WHERE m.guild_id=g.guild_id)::bigint AS members,
				COALESCE((SELECT m.player_id FROM guild_memberships m WHERE m.guild_id=g.guild_id AND m.role=$5 LIMIT 1),0)::bigint AS leader,
				LEAST($4,g.vitality
					+COALESCE((SELECT SUM(LEAST($6,d.amount)-d.folded_amount) FROM player_guild_activity_days d
						JOIN guild_memberships m ON m.player_id=d.player_id
						WHERE m.guild_id=g.guild_id AND d.folded_amount<LEAST($6,d.amount)),0)::bigint
					+COALESCE((SELECT SUM(a.amount) FROM guild_activity_awards a WHERE a.guild_id=g.guild_id AND NOT a.folded),0)::bigint)::bigint AS activity_points
			FROM guilds g
			WHERE g.logical_server_id=$1 AND g.retired_at IS NULL AND ($2='' OR strpos(lower(g.name),lower($2))>0)
			ORDER BY g.guild_id LIMIT $3 OFFSET $7
		) page
	),'[]'::jsonb))::text`, int32(server), search, limit, guild.ActivityGuildCap, int16(guild.Leader), guild.ActivityDailyCap, offset).Scan(&raw)
	if err != nil {
		return nil, 0, err
	}
	var page struct {
		Total int64 `json:"total"`
		Rows  []struct {
			GuildID  int64  `json:"guild_id"`
			Name     string `json:"name"`
			Level    int64  `json:"level"`
			Members  int64  `json:"members"`
			Leader   int64  `json:"leader"`
			Activity int64  `json:"activity_points"`
		} `json:"rows"`
	}
	if err = json.Unmarshal([]byte(raw), &page); err != nil {
		return nil, 0, err
	}
	rows := make([]guildview.OperatorGuildRow, 0, len(page.Rows))
	for _, row := range page.Rows {
		rows = append(rows, guildview.OperatorGuildRow{GuildID: row.GuildID, Name: row.Name, Level: row.Level, Members: row.Members, Leader: row.Leader, ActivityPoints: row.Activity})
	}
	return rows, page.Total, nil
}

// ReadUnfoldedActivityTx is ReadUnfoldedActivity inside the caller's
// transaction, so a guild write never reads a second snapshot.
func (s Store) ReadUnfoldedActivityTx(ctx context.Context, q tx.Queryer, id guild.ID) (int64, error) {
	if q == nil || id <= 0 {
		return 0, errors.New("invalid unfolded activity query")
	}
	var unfolded int64
	err := q.QueryRow(ctx, `SELECT COALESCE((SELECT SUM(LEAST($2,d.amount)-d.folded_amount) FROM player_guild_activity_days d
		JOIN guild_memberships m ON m.player_id=d.player_id WHERE m.guild_id=$1 AND d.folded_amount<LEAST($2,d.amount)),0)::bigint
		+COALESCE((SELECT SUM(amount) FROM guild_activity_awards WHERE guild_id=$1 AND NOT folded),0)::bigint`, int64(id), guild.ActivityDailyCap).Scan(&unfolded)
	return unfolded, err
}
