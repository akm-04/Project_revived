package lvbu

import (
	"errors"

	eventlvbu "gxb.local/backend/v2/internal/foundation/eventlvbu"
)

// Catalogue constants and row shapes are the foundation eventlvbu package so
// the content compiler and this domain share one typed shape (I11A_EVENT_LVBU_V1 §1).
const (
	ContractID    = eventlvbu.ContractID
	PolicyID      = eventlvbu.PolicyID
	PolicyVersion = eventlvbu.PolicyVersion

	ActivityID  = eventlvbu.ActivityID
	DefaultDays = eventlvbu.DefaultDays

	CampaignNodes  = eventlvbu.CampaignNodes
	ShopItemRows   = eventlvbu.ShopItemRows
	ExchangeRows   = eventlvbu.ExchangeRows
	MilestoneRows  = eventlvbu.MilestoneRows
	RankAwardRows  = eventlvbu.RankAwardRows
	TeamGroups     = eventlvbu.TeamGroups
	TeamGroupSize  = eventlvbu.TeamGroupSize
	RandomTeamSize = eventlvbu.RandomTeamSize
	TeamSize       = eventlvbu.TeamSize
	AwardSlots     = eventlvbu.AwardSlots

	DailyWalk        = eventlvbu.DailyWalk
	DailyFreeChanges = eventlvbu.DailyFreeChanges
	DailyFreeSummons = eventlvbu.DailyFreeSummons
)

var (
	ErrInvalid     = errors.New("lvbu invalid request")
	ErrRefused     = errors.New("lvbu refused")
	ErrUnavailable = errors.New("lvbu unavailable")
	ErrNoRow       = errors.New("lvbu state row absent")
)

// Catalogue row aliases keep the domain code reading as one catalogue while
// the JSON shape lives in the shared foundation package.
type (
	Catalog      = eventlvbu.Catalog
	CampaignNode = eventlvbu.CampaignNode
	EventRow     = eventlvbu.EventRow
	ShopItem     = eventlvbu.ShopItem
	Stage        = eventlvbu.Stage
	ExchangeRow  = eventlvbu.ExchangeRow
	Milestone    = eventlvbu.Milestone
	MatchRow     = eventlvbu.MatchRow
	RankAward    = eventlvbu.RankAward
	SummonRow    = eventlvbu.SummonRow
	TeamPool     = eventlvbu.TeamPool
	TeamHero     = eventlvbu.TeamHero
	GiftItem     = eventlvbu.GiftItem
	Gift         = eventlvbu.Gift
	DropboxRow   = eventlvbu.DropboxRow
)

// ParsePipeIDs reads a client "id|id|..." string.
func ParsePipeIDs(raw string) ([]int64, error) {
	ids, err := eventlvbu.ParsePipeIDs(raw)
	if err != nil {
		return nil, ErrInvalid
	}
	return ids, nil
}

// FormatPipeIDs writes the client "id|id|..." shape.
func FormatPipeIDs(ids []int64) string { return eventlvbu.FormatPipeIDs(ids) }
