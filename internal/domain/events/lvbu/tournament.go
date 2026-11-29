package lvbu

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	cd "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/ids"
)

// Tournament constants are I11A_EVENT_LVBU_L3_V1 sections 1-5: nine rounds at
// most, eight wins or two losses end the run, the ten nearest opponents form the
// window, the ladder keeps one hundred rows and one player keeps ten records.
const (
	TournamentFamily      = "LVBU_TOURNAMENT"
	TournamentGeneration  = "I11A_EVENT_LVBU_L3_V1"
	TournamentRounds      = 9
	TournamentWins        = 8
	TournamentLosses      = 2
	TournamentOpponents   = 10
	TournamentRankLimit   = 100
	TournamentRecordsKept = 10

	// TournamentTemplateProfileID is the resolver transform that formats both
	// teams (5 stars, red+1, level 100, max skills).
	TournamentTemplateProfileID = "LVBU_TOURNAMENT_TEMPLATE_V1"

	// TournamentCampaignType is xyd.CampaignType.ARENA and TournamentBattleID is
	// MapBattleID.ARENA, the battle the client replays reports in
	// (LvbuWorldCampusReportWindow.lua:185).
	TournamentCampaignType int64 = 3
	TournamentBattleID     int64 = 111001

	tournamentHeroStars = 5
	tournamentLevel     = 100
	tournamentColor     = 16 // red+1 (misc.regionHeroColor)
)

// Opponent is one candidate the tournament can pair with the player: another
// player's ladder row and frozen team, or a robot the service names.
type Opponent struct {
	PlayerID      int64
	Score         int64
	PartnerIDs    []int64
	Name          string
	AvatarID      int64
	AvatarFrameID int64
	Lev           int64
	ConquerLev    int64
	ConquerLoopID int64
	Robot         bool
}

// Round is one stored tournament fight. The result window reads star, the
// opponent display fields and the two frozen teams (LvbuWorldCampusRecordWindow).
type Round struct {
	PlayerID      int64      `json:"player_id"`
	PlayerName    string     `json:"player_name"`
	AvatarID      int64      `json:"avatar_id"`
	AvatarFrameID int64      `json:"avatar_frame_id"`
	Lev           int64      `json:"lev"`
	ConquerLev    int64      `json:"conquer_lev"`
	ConquerLoopID int64      `json:"conquer_loop_id"`
	SelfTeam      string     `json:"self_team"`
	EnemyTeam     string     `json:"enemy_team"`
	Star          int64      `json:"star"`
	Locator       cd.Locator `json:"combat"`
}

// Reply renders one stored round as the stock result window row.
func (r Round) Reply() map[string]any {
	return map[string]any{"player_id": r.PlayerID, "player_name": r.PlayerName, "avatar_id": r.AvatarID, "avatar_frame_id": r.AvatarFrameID,
		"lev": r.Lev, "conquer_lev": r.ConquerLev, "conquer_loop_id": r.ConquerLoopID, "self_team": r.SelfTeam, "enemy_team": r.EnemyTeam,
		"star": r.Star, "combat": r.Locator}
}

// Record is one tournament run (player_event_lvbu_record).
type Record struct {
	ID           ids.UUID
	OccurrenceID int64
	PlayerID     identity.PlayerID
	CreatedAt    time.Time
	Wins         int64
	Losses       int64
	Dollars      int64
	Rounds       []Round
}

// Candidate is another player's ladder row and team, the tournament pairing
// input before the display profile is read.
type Candidate struct {
	Player     identity.PlayerID
	Score      int64
	PartnerIDs []int64
}

// LadderRow is one player's tournament score in an occurrence.
type LadderRow struct {
	Player identity.PlayerID
	Score  int64
}

// MatchReward is the activity_lvbu_match row of a win count.
type MatchReward struct {
	Dollars int64
	Point   int64
}

// RankedAward is one settled ladder rank and its activity_lvbu_award row.
type RankedAward struct {
	Player identity.PlayerID
	Rank   int64
	Award  RankAward
}

// TournamentOver reports the run stop rule: eight wins or two losses.
func TournamentOver(wins, losses int64) bool {
	return wins >= TournamentWins || losses >= TournamentLosses
}

// MatchRewardFor reads the reward row of a win count (0..8).
func MatchRewardFor(catalog Catalog, wins int64) (MatchReward, error) {
	for _, row := range catalog.Match {
		if row.ID == wins {
			if row.Dollars < 0 || row.Point < 0 {
				return MatchReward{}, fmt.Errorf("%w: match row %d", ErrUnavailable, wins)
			}
			return MatchReward{Dollars: row.Dollars, Point: row.Point}, nil
		}
	}
	return MatchReward{}, fmt.Errorf("%w: no match row for %d wins", ErrUnavailable, wins)
}

// UpRateHundredths is the activity_lvbu_up_add_rate vector in hundredths.
func UpRateHundredths(catalog Catalog) ([]int64, error) {
	raw := catalog.Misc["activity_lvbu_up_add_rate"]
	if strings.TrimSpace(raw) == "" {
		return nil, fmt.Errorf("%w: no up-hero rate", ErrUnavailable)
	}
	parts := strings.Split(raw, "|")
	out := make([]int64, len(parts))
	for index, part := range parts {
		value, err := parseHundredths(part)
		if err != nil || value < 0 {
			return nil, fmt.Errorf("%w: up-hero rate %q", ErrUnavailable, part)
		}
		out[index] = value
	}
	return out, nil
}

// UpRateForStar is the bonus hundredths of the up hero at star; a hero the
// player does not own (star 0) or a star beyond the table adds nothing.
func UpRateForStar(catalog Catalog, star int64) (int64, error) {
	rates, err := UpRateHundredths(catalog)
	if err != nil {
		return 0, err
	}
	if star < 1 || star > int64(len(rates)) {
		return 0, nil
	}
	return rates[star-1], nil
}

// RewardDollars is round(base * (1 + rate)) in integer hundredths.
func RewardDollars(base, rateHundredths int64) int64 {
	if base == 0 || rateHundredths == 0 {
		return base
	}
	return (base*(100+rateHundredths) + 50) / 100
}

// TournamentUpHero is the hero whose star raises the win reward.
func TournamentUpHero(catalog Catalog) (int64, error) {
	hero, err := catalog.MiscInt("lvbu_up_table_id")
	if err != nil || hero <= 0 {
		return 0, fmt.Errorf("%w: no up hero", ErrUnavailable)
	}
	return hero, nil
}

// PickOpponent takes one random opponent among the nearest TournamentOpponents
// not yet met in this run, ordered by |score - ownScore| then player id.
func PickOpponent(candidates []Opponent, ownScore int64, met map[int64]bool, stream *cd.Stream) (Opponent, bool, error) {
	if stream == nil {
		return Opponent{}, false, ErrUnavailable
	}
	ordered := make([]Opponent, 0, len(candidates))
	for _, candidate := range candidates {
		if candidate.PlayerID <= 0 || len(candidate.PartnerIDs) != TeamSize || candidate.Robot {
			continue
		}
		if met[candidate.PlayerID] {
			continue
		}
		ordered = append(ordered, candidate)
	}
	sort.SliceStable(ordered, func(left, right int) bool {
		leftDistance, rightDistance := distance(ordered[left].Score, ownScore), distance(ordered[right].Score, ownScore)
		if leftDistance != rightDistance {
			return leftDistance < rightDistance
		}
		return ordered[left].PlayerID < ordered[right].PlayerID
	})
	if len(ordered) > TournamentOpponents {
		ordered = ordered[:TournamentOpponents]
	}
	if len(ordered) == 0 {
		return Opponent{}, false, nil
	}
	index := stream.Uniform(uint64(len(ordered)))
	return ordered[index], true, nil
}

func distance(score, ownScore int64) int64 {
	if score >= ownScore {
		return score - ownScore
	}
	return ownScore - score
}

// RobotTeam picks five distinct heroes from the 1424 catalogue pool.
func RobotTeam(catalog Catalog, stream *cd.Stream) ([]int64, error) {
	if stream == nil {
		return nil, ErrUnavailable
	}
	seen := make(map[int64]struct{}, len(catalog.TeamHero))
	pool := make([]int64, 0, len(catalog.TeamHero))
	for _, hero := range catalog.TeamHero {
		if hero.HeroID <= 0 {
			continue
		}
		if _, duplicate := seen[hero.HeroID]; duplicate {
			continue
		}
		seen[hero.HeroID] = struct{}{}
		pool = append(pool, hero.HeroID)
	}
	sort.Slice(pool, func(left, right int) bool { return pool[left] < pool[right] })
	if len(pool) < TeamSize {
		return nil, fmt.Errorf("%w: the hero pool has %d heroes", ErrUnavailable, len(pool))
	}
	out := make([]int64, 0, TeamSize)
	for len(out) < TeamSize {
		index := stream.Uniform(uint64(len(pool)))
		out = append(out, pool[index])
		pool = append(pool[:index], pool[index+1:]...)
	}
	return out, nil
}

// OrderedLadder sorts an occurrence's rows by score descending and player id
// ascending; equal scores keep distinct ranks in player-id order.
func OrderedLadder(rows []LadderRow) []LadderRow {
	out := append([]LadderRow(nil), rows...)
	sort.SliceStable(out, func(left, right int) bool {
		if out[left].Score != out[right].Score {
			return out[left].Score > out[right].Score
		}
		return out[left].Player < out[right].Player
	})
	return out
}

// RankedAwards maps the ordered ladder to ranks 1..TournamentRankLimit and the
// activity_lvbu_award row of each rank. Rows with score 0 are not ranked.
func RankedAwards(catalog Catalog, rows []LadderRow) ([]RankedAward, error) {
	ordered := OrderedLadder(rows)
	out := make([]RankedAward, 0, TournamentRankLimit)
	for _, row := range ordered {
		if row.Score <= 0 || int64(len(out)) >= TournamentRankLimit {
			break
		}
		rank := int64(len(out)) + 1
		award, err := RankAwardFor(catalog, rank)
		if err != nil {
			return nil, err
		}
		out = append(out, RankedAward{Player: row.Player, Rank: rank, Award: award})
	}
	return out, nil
}

// RankAwardFor finds the activity_lvbu_award range row of a rank.
func RankAwardFor(catalog Catalog, rank int64) (RankAward, error) {
	if rank < 1 || rank > TournamentRankLimit {
		return RankAward{}, fmt.Errorf("%w: rank %d", ErrInvalid, rank)
	}
	for _, row := range catalog.RankAwards {
		if rank >= row.Range[0] && rank <= row.Range[1] {
			return row, nil
		}
	}
	return RankAward{}, fmt.Errorf("%w: no award row for rank %d", ErrUnavailable, rank)
}

// TournamentTemplate is one TEMPLATE participant at the Lvbu campus level
// (LvbuFestival.formatLvbuCampusHeros): 5 stars, level 100, red+1, the source
// skill vector {100,100,80,60,0,0} (all four normal skills clamp to level 100),
// five equipped slots and their enhancement.
func TournamentTemplate(tableID int64) map[string]any {
	return map[string]any{
		"player_id": int64(0), "partner_id": tableID, "table_id": tableID,
		"star": int64(tournamentHeroStars), "lev": int64(tournamentLevel), "color": int64(tournamentColor),
		"skills":        []any{int64(100), int64(100), int64(80), int64(60), int64(0), int64(0)},
		"equips":        []any{int64(0), int64(1), int64(1), int64(1), int64(1), int64(1)},
		"fumos":         []any{int64(0), int64(1), int64(1), int64(1), int64(1), int64(1)},
		"practice_attr": []any{int64(0), int64(0), int64(0)},
		"skin_ids":      map[string]any{}, "current_skin_id": int64(0), "illusion_skin_id": int64(-1),
		"spirit_equip": []any{}, "spirit_item": []any{},
	}
}

// parseHundredths reads a source decimal rate exactly, as hundredths.
func parseHundredths(raw string) (int64, error) {
	text := strings.TrimSpace(raw)
	if text == "" {
		return 0, errors.New("empty rate")
	}
	negative := text[0] == '-'
	if negative {
		text = text[1:]
	}
	whole, fraction := text, ""
	if point := strings.IndexByte(text, '.'); point >= 0 {
		whole, fraction = text[:point], text[point+1:]
	}
	if whole == "" || len(fraction) > 2 {
		return 0, errors.New("rate precision")
	}
	for _, raw := range whole + fraction {
		if raw < '0' || raw > '9' {
			return 0, errors.New("rate digit")
		}
	}
	value, err := strconv.ParseInt(whole, 10, 64)
	if err != nil {
		return 0, err
	}
	for len(fraction) < 2 {
		fraction += "0"
	}
	cents, err := strconv.ParseInt(fraction, 10, 64)
	if err != nil {
		return 0, err
	}
	value = value*100 + cents
	if negative {
		value = -value
	}
	return value, nil
}
