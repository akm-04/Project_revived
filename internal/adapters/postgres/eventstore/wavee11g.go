package eventstore

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"time"
	"unicode/utf8"

	"gxb.local/backend/v2/internal/adapters/postgres/kernelstore"
	appevents "gxb.local/backend/v2/internal/application/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee11g"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const selectRecentPacketRows = `SELECT COALESCE(jsonb_agg(jsonb_build_object(
	'player_id',player_id,'tier',tier,'choice',choice,'claimed_at',claimed_at,
	'award_body',COALESCE(award_body::text,''),'payload_version',payload_version)
	ORDER BY claimed_at DESC,tier DESC),'[]'::jsonb)::text
FROM (
	SELECT player_id,tier,choice,claimed_at,award_body,payload_version
	FROM player_event_claims
	WHERE occurrence_id=$1 AND period=$2
	ORDER BY claimed_at DESC,tier DESC LIMIT $3
) listed`

// RecentOccurrencePeriodClaimsWithBodyTx reads the newest claim rows of one
// occurrence and period across every player, including the stored body the
// packet list and the grab log need. The page stays bounded.
func (Store) RecentOccurrencePeriodClaimsWithBodyTx(ctx context.Context, query tx.Queryer, occurrenceID int64, period string, limit int) ([]appevents.Claim, error) {
	if query == nil || occurrenceID <= 0 || limit < 1 || limit > d.MaxGrabsPerPacket ||
		!utf8.ValidString(period) || utf8.RuneCountInString(period) < 1 || utf8.RuneCountInString(period) > 32 {
		return nil, errInvalid
	}
	var raw string
	if err := query.QueryRow(ctx, selectRecentPacketRows, occurrenceID, period, limit).Scan(&raw); err != nil {
		return nil, err
	}
	var rows []claimRow
	if err := json.Unmarshal([]byte(raw), &rows); err != nil {
		return nil, err
	}
	out := make([]appevents.Claim, 0, len(rows))
	for _, row := range rows {
		claim := row.domain()
		claim.OccurrenceID = occurrenceID
		claim.Period = period
		out = append(out, claim)
	}
	return out, nil
}

const selectPacketGrabRows = `SELECT COALESCE(jsonb_agg(jsonb_build_object(
	'player_id',player_id,'tier',tier,'choice',choice,'claimed_at',claimed_at,
	'award_body',COALESCE(award_body::text,''),'payload_version',payload_version)
	ORDER BY claimed_at,player_id),'[]'::jsonb)::text
FROM (
	SELECT player_id,tier,choice,claimed_at,award_body,payload_version
	FROM player_event_claims
	WHERE occurrence_id=$1 AND period=$2 AND tier=$3
	ORDER BY claimed_at,player_id LIMIT $4
) listed`

// PacketGrabRowsTx reads the grab rows of one packet in claim order.
func (Store) PacketGrabRowsTx(ctx context.Context, query tx.Queryer, occurrenceID, packetID int64, limit int) ([]appevents.Claim, error) {
	if query == nil || occurrenceID <= 0 || packetID <= 0 || limit < 1 || limit > d.MaxGrabsPerPacket {
		return nil, errInvalid
	}
	var raw string
	if err := query.QueryRow(ctx, selectPacketGrabRows, occurrenceID, d.GrabPeriod, packetID, limit).Scan(&raw); err != nil {
		return nil, err
	}
	var rows []claimRow
	if err := json.Unmarshal([]byte(raw), &rows); err != nil {
		return nil, err
	}
	out := make([]appevents.Claim, 0, len(rows))
	for _, row := range rows {
		claim := row.domain()
		claim.OccurrenceID = occurrenceID
		claim.Period = d.GrabPeriod
		out = append(out, claim)
	}
	return out, nil
}

const selectPlayerPacketLastOrdinals = `SELECT COALESCE(jsonb_object_agg(choice::text,max_tier),'{}'::jsonb)::text
FROM (
	SELECT choice,MAX(tier) AS max_tier
	FROM player_event_claims
	WHERE player_id=$1 AND occurrence_id=$2 AND period=$3
	GROUP BY choice
) grouped`

// PlayerPacketLastOrdinalsTx reads the highest send ordinal one player holds
// per table tier, so last_packets can rebuild the newest packet id of each.
func (Store) PlayerPacketLastOrdinalsTx(ctx context.Context, query tx.Queryer, playerID, occurrenceID int64, period string) (map[int]int64, error) {
	if query == nil || playerID <= 0 || occurrenceID <= 0 ||
		!utf8.ValidString(period) || utf8.RuneCountInString(period) < 1 || utf8.RuneCountInString(period) > 32 {
		return nil, errInvalid
	}
	var raw string
	if err := query.QueryRow(ctx, selectPlayerPacketLastOrdinals, playerID, occurrenceID, period).Scan(&raw); err != nil {
		return nil, err
	}
	grouped := make(map[string]int64)
	if err := json.Unmarshal([]byte(raw), &grouped); err != nil {
		return nil, err
	}
	out := make(map[int]int64, len(grouped))
	for key, ordinal := range grouped {
		tier, err := strconv.ParseInt(key, 10, 64)
		if err != nil {
			return nil, err
		}
		out[int(tier)] = ordinal
	}
	return out, nil
}

const countPlayerPeriodClaimsBetween = `SELECT COUNT(*) FROM player_event_claims
WHERE player_id=$1 AND occurrence_id=$2 AND period=$3 AND claimed_at>=$4 AND claimed_at<$5`

// CountPlayerPeriodClaimsBetweenTx counts one player's claims of one period in
// the half-open [from, to) window. It is one bounded aggregate.
func (Store) CountPlayerPeriodClaimsBetweenTx(ctx context.Context, query tx.Queryer, playerID, occurrenceID int64, period string, from, to time.Time) (int64, error) {
	if query == nil || playerID <= 0 || occurrenceID <= 0 || from.IsZero() || to.IsZero() || !to.After(from) ||
		!utf8.ValidString(period) || utf8.RuneCountInString(period) < 1 || utf8.RuneCountInString(period) > 32 {
		return 0, errInvalid
	}
	var count int64
	if err := query.QueryRow(ctx, countPlayerPeriodClaimsBetween, playerID, occurrenceID, period, from.UTC(), to.UTC()).Scan(&count); err != nil {
		return 0, err
	}
	return count, nil
}

const selectPacketStandings = `WITH scores AS (
	SELECT player_id, SUM((award_body->>'total_money')::bigint) AS score
	FROM player_event_claims
	WHERE occurrence_id=$1 AND period=$2 AND award_body ? 'total_money'
	GROUP BY player_id
), ranked AS (
	SELECT player_id,score,ROW_NUMBER() OVER (ORDER BY score DESC,player_id ASC) AS rank
	FROM scores
)
SELECT COALESCE(jsonb_agg(jsonb_build_object('player_id',player_id,'score',score,'rank',rank) ORDER BY rank),'[]'::jsonb)::text
FROM (SELECT player_id,score,rank FROM ranked ORDER BY rank LIMIT $3) listed`

// PacketStandingsTx reads the bounded 1795 board: every player's total packet
// crystal, ordered by score descending and player id ascending.
func (Store) PacketStandingsTx(ctx context.Context, query tx.Queryer, occurrenceID int64, period string, limit int) ([]d.Standing, error) {
	if query == nil || occurrenceID <= 0 || limit < 1 || limit > d.RankLimit ||
		!utf8.ValidString(period) || utf8.RuneCountInString(period) < 1 || utf8.RuneCountInString(period) > 32 {
		return nil, errInvalid
	}
	var raw string
	if err := query.QueryRow(ctx, selectPacketStandings, occurrenceID, period, limit).Scan(&raw); err != nil {
		return nil, err
	}
	var rows []standingRow
	if err := json.Unmarshal([]byte(raw), &rows); err != nil {
		return nil, err
	}
	out := make([]d.Standing, 0, len(rows))
	for _, row := range rows {
		out = append(out, d.Standing{PlayerID: row.PlayerID, Score: row.Score, Rank: row.Rank})
	}
	return out, nil
}

const selectPlayerPacketStanding = `WITH scores AS (
	SELECT player_id, SUM((award_body->>'total_money')::bigint) AS score
	FROM player_event_claims
	WHERE occurrence_id=$1 AND period=$2 AND award_body ? 'total_money'
	GROUP BY player_id
), ranked AS (
	SELECT player_id,score,ROW_NUMBER() OVER (ORDER BY score DESC,player_id ASC) AS rank
	FROM scores
)
SELECT score,rank FROM ranked WHERE player_id=$3`

// PlayerPacketStandingTx reads one player's 1795 score and place.
func (Store) PlayerPacketStandingTx(ctx context.Context, query tx.Queryer, occurrenceID, playerID int64, period string) (d.Standing, bool, error) {
	if query == nil || occurrenceID <= 0 || playerID <= 0 ||
		!utf8.ValidString(period) || utf8.RuneCountInString(period) < 1 || utf8.RuneCountInString(period) > 32 {
		return d.Standing{}, false, errInvalid
	}
	var row standingRow
	if err := query.QueryRow(ctx, selectPlayerPacketStanding, occurrenceID, period, playerID).Scan(&row.Score, &row.Rank); err != nil {
		if errors.Is(err, kernelstore.ErrNoRows) {
			return d.Standing{}, false, nil
		}
		return d.Standing{}, false, err
	}
	return d.Standing{PlayerID: playerID, Score: row.Score, Rank: row.Rank}, true, nil
}

type standingRow struct {
	PlayerID int64 `json:"player_id"`
	Score    int64 `json:"score"`
	Rank     int64 `json:"rank"`
}
