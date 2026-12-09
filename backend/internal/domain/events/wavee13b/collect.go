package wavee13b

// FishCollectRow is one fish's server-wide best catch: the player holding the
// heaviest catch of that fish and that catch's weight in tenths of a kilogram.
type FishCollectRow struct {
	FishID    int64
	PlayerID  int64
	MaxWeight int64
}
