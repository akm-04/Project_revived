package arena

import (
	"testing"

	d "gxb.local/backend/v2/internal/domain/arena"
	"gxb.local/backend/v2/internal/domain/grant"
)

func TestTournamentRewardManaUsesTheCoinScalar(t *testing.T) {
	lines := tournamentRewardLines(d.TournamentReward{Crystal: 5, Mana: 20000000})
	want := []grant.Line{
		{Kind: grant.ScalarCurrency, ResourceKey: "crystal", Amount: 5},
		{Kind: grant.ScalarCurrency, ResourceKey: "mana", Amount: 20000000},
	}
	if len(lines) != len(want) {
		t.Fatalf("lines = %+v", lines)
	}
	for index := range want {
		got := lines[index]
		if got.Kind != want[index].Kind || got.ResourceKey != want[index].ResourceKey || got.Amount != want[index].Amount {
			t.Fatalf("line %d = %+v, want %+v", index, got, want[index])
		}
	}
}

func TestDeclarationLengthPreservesClientByteSemantics(t *testing.T) {
	for _, check := range []struct {
		value     string
		halfUnits int
	}{{"", 0}, {"Annie", 5}, {"女孩", 4}, {"é", 1}, {"😀", 3}, {"𐀀", 3}, {"\U00040000", 1}} {
		if actual := sourceDeclarationLength(check.value); actual != check.halfUnits {
			t.Fatalf("%q: %d want%d", check.value, actual, check.halfUnits)
		}
	}
}
