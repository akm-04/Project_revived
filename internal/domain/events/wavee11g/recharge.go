package wavee11g

// RechargePackets decomposes one player's cumulative occurrence recharge into
// the sendable packets it earns, highest tier first. RED_ENVELOPE_RULE_TEXT
// notice 2 gives the rule: 10000 diamonds earn a 6000, a 3000, a 600 and a 300
// packet (9900 counted), and 20000 earn three 6000, one 1200 and one 600
// (19800 counted). Tiers is ascending by Amount.
func RechargePackets(charge int64) map[int64]int64 {
	packets := make(map[int64]int64, len(Tiers))
	remaining := charge
	for index := len(Tiers) - 1; index >= 0; index-- {
		tier := Tiers[index]
		if tier.Amount <= 0 {
			continue
		}
		count := remaining / tier.Amount
		if count <= 0 {
			continue
		}
		packets[tier.ID] = count
		remaining -= count * tier.Amount
	}
	return packets
}
