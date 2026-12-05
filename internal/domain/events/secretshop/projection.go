package secretshop

// Details builds the stock MID 229 details object: the buy count, the refresh
// counter, the ten item slots and the six missions in table order
// (Activity1180.lua:29-32, initFlag at :195-204).
func Details(state State, claimed map[int64]struct{}) map[string]any {
	missionInfos := make([]map[string]any, 0, len(missionRows))
	for _, mission := range missionRows {
		isAward := int64(0)
		if _, found := claimed[mission.ID]; found {
			isAward = 1
		}
		missionInfos = append(missionInfos, map[string]any{"id": mission.ID, "is_award": isAward})
	}
	items := state.ItemInfo
	if len(items) == 0 {
		items = []ItemInfo{}
	}
	return map[string]any{
		"buy_count":     state.BuyCount,
		"refresh_times": state.RefreshTimes,
		"item_info":     items,
		"mission_infos": missionInfos,
	}
}
