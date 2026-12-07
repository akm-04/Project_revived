package wavee14d

// MonopolySegment is one animated piece of a dice advance and the tile it
// lands on. A wrap splits the walk so the first piece lands on the start tile.
type MonopolySegment struct {
	Move int64
	Tile int64
}

// MonopolyAdvance moves the journey by steps and splits the path where it wraps
// past tile 18, because the stock window replays one dice animation per
// segment (FifthAnniMonopolyWindow.lua:284-302). It returns the updated state,
// the segments in play order and the number of completed laps. steps is a die
// (one to six) or a type-five bonus (two to four), so at most one wrap fits in
// one call.
func MonopolyAdvance(state MonopolyState, steps int64) (MonopolyState, []MonopolySegment, int64) {
	state = state.Normalize()
	if steps <= 0 {
		return state, nil, 0
	}
	total := state.Position + steps
	if total <= MonopolyTiles {
		state.Position = total
		return state, []MonopolySegment{{Move: steps, Tile: total}}, 0
	}
	// shortcut: dice and bonus steps are at most six, so at most one wrap.
	first := MonopolyTiles + 1 - state.Position
	state.Round++
	state.Position = total - MonopolyTiles
	segments := []MonopolySegment{{Move: first, Tile: 1}}
	if remaining := steps - first; remaining > 0 {
		segments = append(segments, MonopolySegment{Move: remaining, Tile: state.Position})
	}
	return state, segments, 1
}
