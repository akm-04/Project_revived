package events

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

// claimSnapshotSchema is the versioned application snapshot stored in the
// operation receipt for a shared MID 231 transactional claim. It is separate
// from the strict awards-only player_event_claims.award_body payload.
const claimSnapshotSchema = "gxb.events.claim.v1"

const claimSnapshotVersion = 1

type claimSnapshot struct {
	Version        int              `json:"v"`
	Awards         []map[string]any `json:"awards"`
	BaseInfo       map[string]any   `json:"base_info,omitempty"`
	SignTimes      *int64           `json:"sign_times,omitempty"`
	LuckyStar      *int64           `json:"lucky_star,omitempty"`
	GiftTimes      *int64           `json:"gift_times,omitempty"`
	AwardTime      *int64           `json:"award_time,omitempty"`
	ServerTime     *int64           `json:"server_time,omitempty"`
	Counters       map[string]int64 `json:"counters,omitempty"`
	RecordInfo     *RecordInfo      `json:"record_info,omitempty"`
	AwardFlags     []int64          `json:"award_flags,omitempty"`
	ActivityInfo   map[string]any   `json:"activity_info,omitempty"`
	PrayMsg        *string          `json:"pray_msg,omitempty"`
	PrayPlayer     *Prayer          `json:"pray_player,omitempty"`
	WrapAwardBlock bool             `json:"wrap_award_block,omitempty"`
	BuyTimes       map[string]int64 `json:"buy_times,omitempty"`
	NumMap         []int64          `json:"num_map,omitempty"`
	IsAwarded      []int64          `json:"is_awarded,omitempty"`
	ScratchStatus  []int64          `json:"scratch_status,omitempty"`
	CardPos        []int64          `json:"card_pos,omitempty"`
	// ShadowMap, AwardStatus and HoleLocation are event 1070's dig reply.
	ShadowMap    []int64 `json:"shadow_map,omitempty"`
	AwardStatus  []int64 `json:"award_status,omitempty"`
	HoleLocation *int64  `json:"hole_location,omitempty"`
}

// encodeClaimSnapshot validates and encodes the terminal 231 application data.
// Counters keep their int64 values and their zero values; awards are unchanged
// application entries, never reinterpreted.
func encodeClaimSnapshot(result ClaimResult) (json.RawMessage, error) {
	if result.Awards == nil {
		result.Awards = []map[string]any{}
	}
	for name := range result.Counters {
		if name == "" {
			return nil, errors.New("events: empty reward counter name")
		}
	}
	raw, err := json.Marshal(claimSnapshot{
		Version: claimSnapshotVersion, Awards: result.Awards, BaseInfo: result.BaseInfo,
		SignTimes: result.SignTimes, LuckyStar: result.LuckyStar,
		GiftTimes: result.GiftTimes, AwardTime: result.AwardTime, ServerTime: result.ServerTime,
		Counters: result.Counters, RecordInfo: result.RecordInfo, AwardFlags: result.AwardFlags,
		ActivityInfo: result.ActivityInfo, PrayMsg: result.PrayMsg, PrayPlayer: result.PrayPlayer,
		WrapAwardBlock: result.WrapAwardBlock, BuyTimes: result.BuyTimes,
		NumMap: result.NumMap, IsAwarded: result.IsAwarded, ScratchStatus: result.ScratchStatus, CardPos: result.CardPos,
		ShadowMap: result.ShadowMap, AwardStatus: result.AwardStatus, HoleLocation: result.HoleLocation,
	})
	if err != nil {
		return nil, fmt.Errorf("events: claim snapshot: %w", err)
	}
	return raw, nil
}

// decodeClaimSnapshot reads a stored snapshot strictly. Numbers inside awards
// stay exact json.Number literals so a replay never rounds an int64.
func decodeClaimSnapshot(raw json.RawMessage) (ClaimResult, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	decoder.UseNumber()
	var snapshot claimSnapshot
	if err := decoder.Decode(&snapshot); err != nil {
		return ClaimResult{}, fmt.Errorf("events: claim snapshot: %w", err)
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return ClaimResult{}, errors.New("events: claim snapshot has trailing data")
	}
	if snapshot.Version != claimSnapshotVersion {
		return ClaimResult{}, fmt.Errorf("events: claim snapshot version %d is not %d", snapshot.Version, claimSnapshotVersion)
	}
	if snapshot.Awards == nil {
		return ClaimResult{}, errors.New("events: claim snapshot has no awards array")
	}
	return ClaimResult{Awards: snapshot.Awards, BaseInfo: snapshot.BaseInfo, SignTimes: snapshot.SignTimes,
		LuckyStar: snapshot.LuckyStar, GiftTimes: snapshot.GiftTimes, AwardTime: snapshot.AwardTime,
		ServerTime: snapshot.ServerTime, Counters: snapshot.Counters, RecordInfo: snapshot.RecordInfo,
		AwardFlags: snapshot.AwardFlags, ActivityInfo: snapshot.ActivityInfo, PrayMsg: snapshot.PrayMsg,
		PrayPlayer: snapshot.PrayPlayer, WrapAwardBlock: snapshot.WrapAwardBlock, BuyTimes: snapshot.BuyTimes,
		NumMap: snapshot.NumMap, IsAwarded: snapshot.IsAwarded, ScratchStatus: snapshot.ScratchStatus, CardPos: snapshot.CardPos,
		ShadowMap: snapshot.ShadowMap, AwardStatus: snapshot.AwardStatus, HoleLocation: snapshot.HoleLocation}, nil
}

// validateRewardCounters refuses any counter the compiled module did not
// declare, before a receipt is written or a child result is returned.
func validateRewardCounters(result ClaimResult, declared []string) error {
	allowed := make(map[string]struct{}, len(declared))
	for _, name := range declared {
		allowed[name] = struct{}{}
	}
	for name := range result.Counters {
		if _, ok := allowed[name]; !ok {
			return fmt.Errorf("events: reward counter %q is not declared by the module", name)
		}
	}
	return nil
}
