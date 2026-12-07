package eventstore

import (
	"context"
	"encoding/json"
	"time"
	"unicode/utf8"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const selectOccurrencePeriodChoiceCounts = `SELECT COALESCE(jsonb_agg(jsonb_build_array(choice,units)),'[]'::jsonb)::text
FROM (
	SELECT choice,COUNT(*) AS units FROM player_event_claims
	WHERE occurrence_id=$1 AND period=$2 GROUP BY choice
) grouped`

// OccurrencePeriodChoiceCountsTx counts every claim row of one occurrence and
// period per choice across every player. The 1075 firework heat is server-wide,
// so it cannot be derived from one player's bounded page.
func (Store) OccurrencePeriodChoiceCountsTx(ctx context.Context, query tx.Queryer, occurrenceID int64, period string) (map[int64]int64, error) {
	if query == nil || occurrenceID <= 0 || !validPeriodText(period) {
		return nil, errInvalid
	}
	var raw string
	if err := query.QueryRow(ctx, selectOccurrencePeriodChoiceCounts, occurrenceID, period).Scan(&raw); err != nil {
		return nil, err
	}
	var rows [][2]int64
	if err := json.Unmarshal([]byte(raw), &rows); err != nil {
		return nil, err
	}
	out := make(map[int64]int64, len(rows))
	for _, row := range rows {
		out[row[0]] = row[1]
	}
	return out, nil
}

const selectOccurrencePeriodPlayers = `SELECT COALESCE(jsonb_agg(DISTINCT player_id),'[]'::jsonb)::text
FROM player_event_claims WHERE occurrence_id=$1 AND period=$2`

// OccurrencePeriodPlayersTx lists every distinct player with a claim row of one
// occurrence and period. The 1075 heat level-up pays every player who launched.
func (Store) OccurrencePeriodPlayersTx(ctx context.Context, query tx.Queryer, occurrenceID int64, period string) ([]int64, error) {
	if query == nil || occurrenceID <= 0 || !validPeriodText(period) {
		return nil, errInvalid
	}
	var raw string
	if err := query.QueryRow(ctx, selectOccurrencePeriodPlayers, occurrenceID, period).Scan(&raw); err != nil {
		return nil, err
	}
	var players []int64
	if err := json.Unmarshal([]byte(raw), &players); err != nil {
		return nil, err
	}
	return players, nil
}

func validPeriodText(period string) bool {
	return utf8.ValidString(period) && utf8.RuneCountInString(period) >= 1 && utf8.RuneCountInString(period) <= 32
}

const selectRecentOccurrencePeriodClaims = `SELECT COALESCE(jsonb_agg(jsonb_build_object(
	'player_id',player_id,'tier',tier,'choice',choice,'claimed_at',claimed_at)
	ORDER BY claimed_at DESC,tier DESC),'[]'::jsonb)::text
FROM (
	SELECT player_id,tier,choice,claimed_at FROM player_event_claims
	WHERE occurrence_id=$1 AND period=$2
	ORDER BY claimed_at DESC,tier DESC LIMIT $3
) listed`

type recentClaimRow struct {
	PlayerID  int64     `json:"player_id"`
	Tier      int64     `json:"tier"`
	Choice    int       `json:"choice"`
	ClaimedAt time.Time `json:"claimed_at"`
}

// RecentOccurrencePeriodClaimsTx reads the newest claim rows of one occurrence
// and period across every player. The 1075 firework sky is shared, so its
// details must include other players' recent launches; the page stays bounded.
func (Store) RecentOccurrencePeriodClaimsTx(ctx context.Context, query tx.Queryer, occurrenceID int64, period string, limit int) ([]appevents.Claim, error) {
	if query == nil || occurrenceID <= 0 || limit < 1 || limit > 200 ||
		!utf8.ValidString(period) || utf8.RuneCountInString(period) < 1 || utf8.RuneCountInString(period) > 32 {
		return nil, errInvalid
	}
	var raw string
	if err := query.QueryRow(ctx, selectRecentOccurrencePeriodClaims, occurrenceID, period, limit).Scan(&raw); err != nil {
		return nil, err
	}
	var rows []recentClaimRow
	if err := json.Unmarshal([]byte(raw), &rows); err != nil {
		return nil, err
	}
	out := make([]appevents.Claim, 0, len(rows))
	for _, row := range rows {
		out = append(out, appevents.Claim{
			PlayerID: row.PlayerID, OccurrenceID: occurrenceID, Tier: row.Tier,
			Period: period, Choice: row.Choice, ClaimedAt: row.ClaimedAt.UTC(),
		})
	}
	return out, nil
}
