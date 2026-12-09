package wavee10d

import "fmt"

const (
	// ContractSummonSingle and ContractSummonTen are the request ids of MID
	// 3005 (Activity1223.lua:129-131, :191-193).
	ContractSummonSingle int64 = 1
	ContractSummonTen    int64 = 2
	// ContractSingleDraws and ContractTenDraws are the draws one request buys.
	// Ten draws is misc.lua activity_tie_normal_safe, the bundle that
	// guarantees at least one 3-star girl.
	ContractSingleDraws int64 = 1
	ContractTenDraws    int64 = 10
	// ContractRareSafe and ContractUpSafe are misc.lua activity_tie_rare_safe
	// and activity_tie_up_safe: the draw that reaches them is forced to a
	// Grand (rarity <= 2) or the Top reward (rarity 1).
	ContractRareSafe int64 = 30
	ContractUpSafe   int64 = 50
)

// ContractRow is one activity_contract.lua row. Rarity 1 is the Up girl
// (10001271), 2 a Grand girl, 3 a 3-star girl and 4 an item or hero fragment;
// the browse window shows rarities 1-3 as hero avatars and 4 as items
// (ActivityContractBrowseWindow.lua:10-19). VIPLimit is the row's vip_limit
// column; every row carries 0, so the whole table is the draw pool.
type ContractRow struct {
	ID       int64
	Rarity   int64
	ItemID   int64
	Num      int64
	Rate     int64
	VIPLimit int64
}

// ContractRows is activity_contract.lua in row order. The rates of all rows
// sum to 10000.
var ContractRows = []ContractRow{
	{ID: 1, Rarity: 1, ItemID: 10001271, Num: 1, Rate: 5, VIPLimit: 0},
	{ID: 2, Rarity: 2, ItemID: 10001259, Num: 1, Rate: 30, VIPLimit: 0},
	{ID: 3, Rarity: 2, ItemID: 10001257, Num: 1, Rate: 30, VIPLimit: 0},
	{ID: 4, Rarity: 2, ItemID: 10001239, Num: 1, Rate: 30, VIPLimit: 0},
	{ID: 5, Rarity: 2, ItemID: 10001082, Num: 1, Rate: 30, VIPLimit: 0},
	{ID: 6, Rarity: 3, ItemID: 10001115, Num: 1, Rate: 60, VIPLimit: 0},
	{ID: 7, Rarity: 3, ItemID: 10001164, Num: 1, Rate: 60, VIPLimit: 0},
	{ID: 8, Rarity: 3, ItemID: 10001159, Num: 1, Rate: 60, VIPLimit: 0},
	{ID: 9, Rarity: 3, ItemID: 10001141, Num: 1, Rate: 60, VIPLimit: 0},
	{ID: 10, Rarity: 3, ItemID: 10001039, Num: 1, Rate: 60, VIPLimit: 0},
	{ID: 11, Rarity: 3, ItemID: 10001057, Num: 1, Rate: 60, VIPLimit: 0},
	{ID: 12, Rarity: 3, ItemID: 10001058, Num: 1, Rate: 60, VIPLimit: 0},
	{ID: 13, Rarity: 3, ItemID: 10001066, Num: 1, Rate: 60, VIPLimit: 0},
	{ID: 14, Rarity: 3, ItemID: 10001132, Num: 1, Rate: 30, VIPLimit: 0},
	{ID: 15, Rarity: 3, ItemID: 10001133, Num: 1, Rate: 30, VIPLimit: 0},
	{ID: 16, Rarity: 3, ItemID: 10001136, Num: 1, Rate: 30, VIPLimit: 0},
	{ID: 17, Rarity: 3, ItemID: 10001142, Num: 1, Rate: 30, VIPLimit: 0},
	{ID: 18, Rarity: 3, ItemID: 10001212, Num: 1, Rate: 30, VIPLimit: 0},
	{ID: 19, Rarity: 3, ItemID: 10001214, Num: 1, Rate: 30, VIPLimit: 0},
	{ID: 20, Rarity: 3, ItemID: 10001216, Num: 1, Rate: 30, VIPLimit: 0},
	{ID: 21, Rarity: 3, ItemID: 10001222, Num: 1, Rate: 30, VIPLimit: 0},
	{ID: 22, Rarity: 3, ItemID: 10001227, Num: 1, Rate: 30, VIPLimit: 0},
	{ID: 23, Rarity: 3, ItemID: 10001231, Num: 1, Rate: 30, VIPLimit: 0},
	{ID: 24, Rarity: 3, ItemID: 10001183, Num: 1, Rate: 30, VIPLimit: 0},
	{ID: 25, Rarity: 3, ItemID: 10001186, Num: 1, Rate: 30, VIPLimit: 0},
	{ID: 26, Rarity: 4, ItemID: 40001208, Num: 5, Rate: 330, VIPLimit: 0},
	{ID: 27, Rarity: 4, ItemID: 40001018, Num: 5, Rate: 330, VIPLimit: 0},
	{ID: 28, Rarity: 4, ItemID: 40001038, Num: 5, Rate: 330, VIPLimit: 0},
	{ID: 29, Rarity: 4, ItemID: 40001039, Num: 5, Rate: 330, VIPLimit: 0},
	{ID: 30, Rarity: 4, ItemID: 40001057, Num: 5, Rate: 330, VIPLimit: 0},
	{ID: 31, Rarity: 4, ItemID: 40001058, Num: 5, Rate: 330, VIPLimit: 0},
	{ID: 32, Rarity: 4, ItemID: 40001066, Num: 5, Rate: 330, VIPLimit: 0},
	{ID: 33, Rarity: 4, ItemID: 90001022, Num: 5, Rate: 300, VIPLimit: 0},
	{ID: 34, Rarity: 4, ItemID: 40001042, Num: 5, Rate: 350, VIPLimit: 0},
	{ID: 35, Rarity: 4, ItemID: 40001054, Num: 5, Rate: 350, VIPLimit: 0},
	{ID: 36, Rarity: 4, ItemID: 40001135, Num: 5, Rate: 350, VIPLimit: 0},
	{ID: 37, Rarity: 4, ItemID: 50001174, Num: 1, Rate: 350, VIPLimit: 0},
	{ID: 38, Rarity: 4, ItemID: 50001175, Num: 1, Rate: 350, VIPLimit: 0},
	{ID: 39, Rarity: 4, ItemID: 50001126, Num: 1, Rate: 350, VIPLimit: 0},
	{ID: 40, Rarity: 4, ItemID: 50001130, Num: 1, Rate: 350, VIPLimit: 0},
	{ID: 41, Rarity: 4, ItemID: 50001181, Num: 1, Rate: 350, VIPLimit: 0},
	{ID: 42, Rarity: 4, ItemID: 50001375, Num: 1, Rate: 400, VIPLimit: 0},
	{ID: 43, Rarity: 4, ItemID: 50001475, Num: 2, Rate: 400, VIPLimit: 0},
	{ID: 44, Rarity: 4, ItemID: 50001476, Num: 1, Rate: 400, VIPLimit: 0},
	{ID: 45, Rarity: 4, ItemID: 50005015, Num: 1, Rate: 400, VIPLimit: 0},
	{ID: 46, Rarity: 4, ItemID: 50001179, Num: 1, Rate: 400, VIPLimit: 0},
	{ID: 47, Rarity: 4, ItemID: 20001092, Num: 1, Rate: 400, VIPLimit: 0},
	{ID: 48, Rarity: 4, ItemID: 20001091, Num: 1, Rate: 400, VIPLimit: 0},
	{ID: 49, Rarity: 4, ItemID: 50001005, Num: 5, Rate: 400, VIPLimit: 0},
	{ID: 50, Rarity: 4, ItemID: 50001011, Num: 3, Rate: 425, VIPLimit: 0},
}

// ContractPity is the stored counter pair: the draws since the last Top and
// Grand hits. Only ten pulls advance it; a single pull does not count.
type ContractPity struct {
	UpCount   int64 `json:"up_count"`
	RareCount int64 `json:"rare_count"`
}

// ContractSummonDraws maps the client's request id to its draw count.
func ContractSummonDraws(id int64) (int64, error) {
	switch id {
	case ContractSummonSingle:
		return ContractSingleDraws, nil
	case ContractSummonTen:
		return ContractTenDraws, nil
	default:
		return 0, fmt.Errorf("%w: summon id %d", ErrInvalid, id)
	}
}

// ContractNormalized clamps stored counters into the window the guarantees
// read, so a corrupt row cannot skip a guarantee.
func ContractNormalized(pity ContractPity) ContractPity {
	pity.UpCount = clamp(pity.UpCount, 0, ContractUpSafe-1)
	pity.RareCount = clamp(pity.RareCount, 0, ContractRareSafe-1)
	return pity
}

// ContractCeiling is the highest rarity the next ten-pull draw may roll: 1 for
// the Up safety, 2 for the Rare safety, 3 for the bundle's girl guarantee, and
// 0 when no guarantee applies. The Up safety wins because it also satisfies
// the Rare one.
func ContractCeiling(pity ContractPity, ordinal, draws int64, girlDrawn bool) int64 {
	if pity.UpCount+1 >= ContractUpSafe {
		return 1
	}
	if pity.RareCount+1 >= ContractRareSafe {
		return 2
	}
	if !girlDrawn && ordinal == draws-1 {
		return 3
	}
	return 0
}

// ContractPick rolls one row from the rows at or below ceiling, weighted by
// the table rates. A zero ceiling means every row.
func ContractPick(ceiling int64, value uint64) (ContractRow, error) {
	rows := make([]ContractRow, 0, len(ContractRows))
	rates := make([]int64, 0, len(ContractRows))
	for _, row := range ContractRows {
		if ceiling > 0 && row.Rarity > ceiling {
			continue
		}
		rows = append(rows, row)
		rates = append(rates, row.Rate)
	}
	if len(rows) == 0 {
		return ContractRow{}, fmt.Errorf("%w: empty contract pool", ErrInvalid)
	}
	index, err := WeightedIndex(rates, value)
	if err != nil {
		return ContractRow{}, err
	}
	return rows[index], nil
}

// ContractAdvance applies one drawn row to the counters.
func ContractAdvance(pity ContractPity, row ContractRow) ContractPity {
	if row.Rarity == 1 {
		pity.UpCount = 0
	} else {
		pity.UpCount++
	}
	if row.Rarity <= 2 {
		pity.RareCount = 0
	} else {
		pity.RareCount++
	}
	return pity
}

// ContractSingle picks one unrestricted row: a single pull stays outside the
// ten-pull guarantees (ACTIVITY_CONTRACT_TEXT_7).
func ContractSingle(value uint64) (ContractRow, error) {
	return ContractPick(0, value)
}

// ContractTenDraw rolls one ten pull from one uniform value per draw. Every
// draw sees the guarantees and the counters advance after each row, so a hit
// inside the bundle resets them.
func ContractTenDraw(pity ContractPity, values [ContractTenDraws]uint64) ([]ContractRow, ContractPity, error) {
	pity = ContractNormalized(pity)
	rows := make([]ContractRow, 0, ContractTenDraws)
	girlDrawn := false
	for ordinal := int64(0); ordinal < ContractTenDraws; ordinal++ {
		row, err := ContractPick(ContractCeiling(pity, ordinal, ContractTenDraws, girlDrawn), values[ordinal])
		if err != nil {
			return nil, pity, err
		}
		girlDrawn = girlDrawn || row.Rarity <= 3
		pity = ContractAdvance(pity, row)
		rows = append(rows, row)
	}
	return rows, pity, nil
}
