package wavee14d

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee14d"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type testBoard struct {
	boss   []appevents.RankEntry
	party  []appevents.RankEntry
	people []identity.PlayerID
}

func (b testBoard) WaveE13AHurtTotalTx(context.Context, tx.Queryer, int64, string) (int64, error) {
	return 0, nil
}
func (b testBoard) WaveE13AHurtRankTx(_ context.Context, _ tx.Queryer, _ int64, period string, _ int) ([]appevents.RankEntry, error) {
	if period == d.BossRankPeriod {
		return b.boss, nil
	}
	return b.party, nil
}
func (b testBoard) WaveE13APlayerRankTx(context.Context, tx.Queryer, int64, string, identity.PlayerID) (int64, error) {
	return 0, nil
}
func (b testBoard) WaveE14DParticipantsTx(context.Context, tx.Queryer, int64, string) ([]identity.PlayerID, error) {
	return b.people, nil
}

type testQueryer struct{}

func (testQueryer) QueryRow(context.Context, string, ...any) tx.Row { return nil }

type testClaims struct{}

func (testClaims) ClaimTx(context.Context, tx.Queryer, int64, int64, int64, string) (*appevents.Claim, error) {
	return nil, nil
}
func (testClaims) ClaimRowsTx(context.Context, tx.Queryer, int64, int64, string) ([]appevents.Claim, error) {
	return nil, nil
}
func (testClaims) InsertClaimTx(_ context.Context, _ tx.Tx, claim appevents.Claim) (appevents.Claim, bool, error) {
	return claim, true, nil
}
func (testClaims) UpdateClaimReplyTx(context.Context, tx.Tx, appevents.Claim, json.RawMessage) error {
	return nil
}

func TestRankedPageMergesBoardsAndParticipants(t *testing.T) {
	child := &Child{Claims: testClaims{}, Board: testBoard{
		boss:   []appevents.RankEntry{{PlayerID: 11, Rank: 1, Score: 900}, {PlayerID: 12, Rank: 2, Score: 800}},
		party:  []appevents.RankEntry{{PlayerID: 21, Rank: 1, Score: 500}},
		people: []identity.PlayerID{11, 31},
	}}
	occurrence := events.Occurrence{ID: 7, ActivityID: d.ActivityID}
	page, err := child.RankedPageTx(context.Background(), testQueryer{}, occurrence, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(page) != 4 {
		t.Fatalf("page %+v", page)
	}
	if page[0].Rank != 1 || page[1].Rank != 2 || page[2].Rank != 1001 || page[3].Rank != 2001 {
		t.Fatalf("synthetic ranks %+v", page)
	}
	if page[3].PlayerID != 31 {
		t.Fatalf("participant %d, want the one not on the boss board", page[3].PlayerID)
	}
	next, err := child.RankedPageTx(context.Background(), testQueryer{}, occurrence, 1001, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(next) != 1 || next[0].Rank != 2001 {
		t.Fatalf("after page %+v", next)
	}
}

func TestAwardFlagsAreEightEntries(t *testing.T) {
	flags := isAwardFlags(map[int64]bool{1: true, 3: true})
	if len(flags) != 8 || flags[0] != 1 || flags[1] != 0 || flags[2] != 1 {
		t.Fatalf("flags %+v", flags)
	}
}

func TestMailLinesDropNonPositiveAmounts(t *testing.T) {
	lines := mailLines([]events.RewardLine{
		{Kind: events.RewardKindItem, ItemID: 5, Amount: 2},
		{Kind: events.RewardKindCurrency, ResourceKey: "crystal", Amount: 0},
	})
	if len(lines) != 1 || lines[0].ItemID != 5 {
		t.Fatalf("lines %+v", lines)
	}
}

func TestRuleErrorMapping(t *testing.T) {
	if !errors.Is(ruleError(d.ErrInvalid), appevents.ErrClaimMalformed) {
		t.Fatal("invalid did not map to malformed")
	}
	if !errors.Is(ruleError(d.ErrRefused), appevents.ErrClaimRejected) {
		t.Fatal("refused did not map to rejected")
	}
}
