package wavee11e

// campaign_dropbox.lua rows 9800005..9800009 and 9800014. Every one of the six
// drops StickItemID; the rows differ only in increase_rate, out of 10000.
const (
	DropCampaignNormalBox int64 = 9800005
	DropCampaignEliteBox  int64 = 9800006
	DropVendingDiamondBox int64 = 9800007
	DropVendingSXBox      int64 = 9800008
	DropVendingTicketBox  int64 = 9800009
	DropGachaBox          int64 = 9800014

	// misc.lua stick_fu_campaign_drop_daily_limit and
	// stick_fu_summon_drop_weekly_limit.
	CampaignDropDailyLimit int64 = 9999
	SummonDropWeeklyLimit  int64 = 9999
	// StickDropScale is the increase_rate denominator; 10000 is certain.
	StickDropScale int64 = 10000
)

// StickDropRate is the increase_rate of one 1138 campaign_dropbox row.
func StickDropRate(boxID int64) (int64, bool) {
	switch boxID {
	case DropCampaignNormalBox:
		return 2500, true
	case DropCampaignEliteBox:
		return 5000, true
	case DropVendingDiamondBox:
		return 2000, true
	case DropVendingSXBox:
		return 3000, true
	case DropVendingTicketBox:
		return 3000, true
	case DropGachaBox:
		return 12000, true
	}
	return 0, false
}

// StickDropHits reports whether one roll in [0,10000) lands under rate.
func StickDropHits(rate int64, roll uint64) bool {
	return rate > 0 && int64(roll%uint64(StickDropScale)) < rate
}
