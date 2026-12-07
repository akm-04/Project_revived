package wavee14a

import (
	"strconv"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/application/playerdirectory"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee14a"
	"gxb.local/backend/v2/internal/domain/identity"
)

// InfoReply is MID 2880 POLAR_NIGHT_INFO. AllNight.lua:28-38 stores every
// field and the light-gacha window reads pool_info.drop_info on open.
func InfoReply(occurrence events.Occurrence, gacha d.GachaState, bossRank, selfDamage int64, awarded []int64, stage int64) map[string]any {
	start := occurrence.StartsAt.Unix()
	var end int64
	if occurrence.EndsAt != nil {
		end = occurrence.EndsAt.Unix()
	}
	flags := d.BossState{Awarded: awarded}.Normalize().AwardFlags()
	return map[string]any{
		"fruit":         int64(0),
		"AllNight_slot": int64(0),
		"start_time":    start,
		"end_time":      end,
		"stage":         stage,
		"pool_info": map[string]any{
			"base_info": map[string]any{"pool_id": gacha.PoolID},
			"drop_info": gacha.DropInfoCopy(),
		},
		"gacha_info": map[string]any{"award_times": gacha.AwardTimes},
		"boss_info": map[string]any{
			"rank":           bossRank,
			"self_damage":    selfDamage,
			"person_awarded": flags,
		},
	}
}

// CampaignList is the string-keyed campaign map Activity1199.lua:84-85 and
// AllNightMapWindow.lua index by tostring(campaign id).
func CampaignList(state d.MapState) map[string]any {
	out := make(map[string]any, len(d.Campaigns))
	for _, campaign := range d.Campaigns {
		out[strconv.FormatInt(campaign.ID, 10)] = map[string]any{"star": state.StarOf(campaign.ID)}
	}
	return out
}

// CampaignInfoReply is MID 2881 POLAR_NIGHT_CAMPAIGH_INFO (sic).
func CampaignInfoReply(state d.MapState) map[string]any {
	return map[string]any{
		"base_info": map[string]any{
			"first_enter": d.FirstEnterFlag(state.FirstEnter),
			"star_award":  state.StarAwardFlags(),
			"total_star":  state.TotalStars(),
		},
		"campaign_list": CampaignList(state),
	}
}

// BossRankReply is MID 2892 POLAR_NIGHT_BOSS_RANK. AllNightBossRankWindow.lua
// reads rank_list[i].damage and .player_info.{avatar_id,avatar_frame_id,lev,
// conquer_lev,conquer_loop_id,player_name,region}.
func BossRankReply(ranks []appevents.RankEntry, profiles map[identity.PlayerID]playerdirectory.Profile, region int64) map[string]any {
	list := make([]any, 0, len(ranks))
	for _, entry := range ranks {
		profile := profiles[entry.PlayerID]
		list = append(list, map[string]any{
			"damage":      entry.Score,
			"player_info": playerInfo(profile, entry.Rank, region),
		})
	}
	return map[string]any{"rank_list": list}
}

func playerInfo(profile playerdirectory.Profile, rank, region int64) map[string]any {
	return map[string]any{
		"avatar_id":       profile.AvatarID,
		"avatar_frame_id": profile.AvatarFrameID,
		"lev":             profile.Level,
		"conquer_lev":     profile.ConquerLevel,
		"conquer_loop_id": profile.ConquerLoopID,
		"player_name":     profile.Name,
		"region":          region,
		"rank":            rank,
	}
}

// MapResultReply is MID 2883 POLAR_NIGHT_FIGHT_RESULT: BattleCreate.lua:4457
// iterates items[] by item_id and item_num.
func MapResultReply(items []map[string]any) map[string]any {
	return map[string]any{"items": items}
}

// SweepReply is MID 2884 POLAR_NIGHT_SWEEP. The stock sweep window reads
// items[][] (per sweep), economys[], additional[], campaign and award_infos.
// challenge and trial stay absent: the window reads them only when non-nil and
// the event map has neither.
func SweepReply(rows [][]map[string]any, campaign d.Campaign) map[string]any {
	// shortcut: the generated 2884 obligation flattens items[][] to
	// items[].item_id, so the conformance edge logs a violation on every sweep;
	// the stock client needs the per-sweep row, so fix the extractor, not this
	// shape.
	economys := make([]any, 0, len(rows))
	for range rows {
		economys = append(economys, map[string]any{"mana": campaign.Mana, "exp": int64(0)})
	}
	return map[string]any{
		"items":       rows,
		"economys":    economys,
		"additional":  []any{},
		"award_infos": []any{},
		"campaign": map[string]any{
			"campaign_id": campaign.ID,
			// The event map has no daily limit or reset; the stock campaign
			// row shape only needs these keys present.
			"daily_limit": int64(-1),
			"reset_count": int64(0),
		},
	}
}

// StarAwardReply is MID 2885 POLAR_NIGHT_STAR_AWARDS.
func StarAwardReply(awards []map[string]any, flags []int64) map[string]any {
	return map[string]any{
		"awards":    awards,
		"base_info": map[string]any{"star_award": flags},
	}
}

// LightAward is one 2887/2890 award. table_id is the item id the client's
// ball animation compares against ActivityPolarNightGachaTable:itemId.
func LightAward(itemID, num int64) map[string]any {
	return map[string]any{"table_id": itemID, "item_id": itemID, "item_num": num}
}

// LightDrawReply is MID 2887 POLAR_NIGHT_LIGHT_GACHA_DRAW.
func LightDrawReply(awards []map[string]any, state d.GachaState) map[string]any {
	return map[string]any{"awards": awards, "drop_info": state.DropInfoCopy()}
}

// NextPoolReply is MID 2888 POLAR_NIGHT_LIGHT_GACHA_NEXT_POOL.
func NextPoolReply(state d.GachaState) map[string]any {
	return map[string]any{
		"base_info": map[string]any{"pool_id": state.PoolID},
		"drop_info": state.DropInfoCopy(),
	}
}

// DarkDrawReply is MID 2890 POLAR_NIGHT_DARK_GACHA_DRAW.
func DarkDrawReply(awards []map[string]any, awardTimes int64) map[string]any {
	return map[string]any{"award_times": awardTimes, "awards": awards}
}

// ExtraReply is MID 2891 POLAR_NIGHT_DARK_GACHA_GET_EXTRA. The window consumes
// only awards[1], so a one-item gift answers a one-element array.
func ExtraReply(awards []map[string]any, awardTimes int64) map[string]any {
	return map[string]any{"award_times": awardTimes, "awards": awards}
}

// BossResultReply is MID 2894 POLAR_NIGHT_BOSS_FIGHT_RESULT.
func BossResultReply(selfRank, selfDamage int64, pre map[string]any, awards []map[string]any, code int64) map[string]any {
	body := map[string]any{
		"self_rank":   selfRank,
		"self_damage": selfDamage,
		"pre_np_info": pre,
		"awards":      awards,
	}
	if code != 0 {
		body["error_code"] = code
	}
	return body
}

// AwardReply is MID 2896 POLAR_NIGHT_BOSS_GET_AWARD.
func AwardReply(awards []map[string]any) map[string]any {
	return map[string]any{"awards": awards}
}

// EmptyPreNPC is pre_np_info when the viewer has no player above them.
func EmptyPreNPC() map[string]any {
	return map[string]any{
		"rank": int64(0), "avatar_id": int64(0), "avatar_frame_id": int64(0),
		"player_name": "", "region": int64(0), "lev": int64(0),
		"conquer_lev": int64(0), "conquer_loop_id": int64(0), "damage": int64(0),
	}
}

// PreNPC is the player one rank above the viewer.
func PreNPC(profile playerdirectory.Profile, rank, damage, region int64) map[string]any {
	return map[string]any{
		"rank": rank, "avatar_id": profile.AvatarID, "avatar_frame_id": profile.AvatarFrameID,
		"player_name": profile.Name, "region": region, "lev": profile.Level,
		"conquer_lev": profile.ConquerLevel, "conquer_loop_id": profile.ConquerLoopID, "damage": damage,
	}
}

// EmptyItems is the success body of a result without an open attempt: the
// client only checks the 200 and reads items, so nothing is granted.
func EmptyItems() map[string]any { return map[string]any{"items": []any{}} }
