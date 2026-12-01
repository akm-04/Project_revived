package combatresolver

import (
	"testing"

	lua "github.com/yuin/gopher-lua"
)

// TestNormalizePreparedPlayersRestoresNumericKeys pins the bench failure of
// 2026-12-01: a TOP_FLOOR job's players map came back from canonical JSON with
// string keys, so bootstrap's input.players[actor.player] was nil.
func TestNormalizePreparedPlayersRestoresNumericKeys(t *testing.T) {
	state := lua.NewState(lua.Options{SkipOpenLibs: true})
	defer state.Close()
	value, err := fromJSON(state, []byte(`{"players":{"125005":{"album":[1,2],"books":{"7":3}}}}`))
	if err != nil {
		t.Fatal(err)
	}
	input := value.(*lua.LTable)
	if err := normalizePreparedPlayers(state, input); err != nil {
		t.Fatal(err)
	}
	// The production VM profile lowers lua.MaxArrayIndex to SparseArrayLimit
	// (resolver.go:224), so a player number above it lives in the table's
	// dictionary part: the bootstrap's players[actor.player] is RawGet.
	row, ok := input.RawGetString("players").(*lua.LTable).RawGet(lua.LNumber(125005)).(*lua.LTable)
	if !ok {
		t.Fatal("player 125005 is not reachable by its number")
	}
	if row.RawGetString("books").(*lua.LTable).RawGetInt(7) != lua.LNumber(3) {
		t.Fatal("exclusive book 7 is not reachable by its number")
	}
	if row.RawGetString("album").(*lua.LTable).RawGetInt(2) != lua.LNumber(2) {
		t.Fatal("album sequence changed")
	}
	bad, _ := fromJSON(state, []byte(`{"players":{"x":{}}}`))
	if err := normalizePreparedPlayers(state, bad.(*lua.LTable)); err == nil {
		t.Fatal("a non-numeric player key was accepted")
	}
}
