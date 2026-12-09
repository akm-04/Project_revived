package ranking

import (
	"testing"

	"gxb.local/backend/v2/internal/application/playerroot"
	"gxb.local/backend/v2/internal/domain/identity"
)

func refreshPage(ids ...identity.PlayerID) []playerroot.Root {
	out := make([]playerroot.Root, 0, len(ids))
	for _, id := range ids {
		out = append(out, playerroot.Root{PlayerID: id, LogicalServerID: 1})
	}
	return out
}

// A short page is the end of the server's player ids, so the next run starts
// over; a full page resumes at the next id.
func TestNextRefreshCursorWrapsOnlyAfterAShortPage(t *testing.T) {
	cases := []struct {
		name string
		page []playerroot.Root
		want identity.PlayerID
	}{
		{name: "full page resumes after the last player", page: refreshPage(1, 2), want: 2},
		{name: "short page wraps to the start", page: refreshPage(7), want: 0},
		{name: "empty page wraps to the start", page: nil, want: 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := nextRefreshCursor(c.page, 2); got != c.want {
				t.Fatalf("nextRefreshCursor(%v)=%d want %d", c.page, got, c.want)
			}
		})
	}
}

// Seven players, two per batch, two batches per run: run 1 persists 4, run 2
// resumes at 4 and wraps to 0, run 3 starts from 0 again.
func TestRefreshCursorWalksAServerAcrossRuns(t *testing.T) {
	players := []identity.PlayerID{1, 2, 3, 4, 5, 6, 7}
	const limit, maxBatches = 2, 2
	run := func(cursor identity.PlayerID) identity.PlayerID {
		for batch := 0; batch < maxBatches; batch++ {
			page := []playerroot.Root{}
			for _, player := range players {
				if player > cursor && len(page) < limit {
					page = append(page, playerroot.Root{PlayerID: player, LogicalServerID: 1})
				}
			}
			cursor = nextRefreshCursor(page, limit)
			if len(page) < limit {
				break
			}
		}
		return cursor
	}
	if got := run(0); got != 4 {
		t.Fatalf("run 1 cursor=%d want 4", got)
	}
	if got := run(4); got != 0 {
		t.Fatalf("run 2 cursor=%d want 0", got)
	}
	if got := run(0); got != 4 {
		t.Fatalf("run 3 cursor=%d want 4", got)
	}
}
