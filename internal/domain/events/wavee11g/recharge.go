package wavee11g

// RechargePackets decomposes one player's cumulative occurrence recharge into
// the sendable packets it earns, highest tier first. RED_ENVELOPE_RULE_TEXT
// notice 2 gives the rule: 10000 diamonds earn a 6000, a 3000, a 600 and a 300
// packet (9900 counted), and 20000 earn three 6000, one 1200 and one 600
// (19800 counted). Tiers is ascending by Amount.
func RechargePackets(charge int64) map[int64]int64 {
	if charge <= 0 {
		return map[int64]int64{}
	}
	return RechargePacketTiers(map[int64]int64{charge: 1})
}

// RechargePacketTiers decomposes each distinct charge row value separately and
// sums the packet counts, because the client counts every separate recharge:
// ten 300-diamond charges earn ten 300-tier packets, never one 3000-tier
// packet (RED_ENVELOPE_RULE_TEXT notice 1). charges maps a row's qualifying
// diamonds to how many such rows the window holds.
func RechargePacketTiers(charges map[int64]int64) map[int64]int64 {
	packets := make(map[int64]int64, len(Tiers))
	for amount, rows := range charges {
		if amount <= 0 || rows <= 0 {
			continue
		}
		remaining := amount
		for index := len(Tiers) - 1; index >= 0; index-- {
			tier := Tiers[index]
			if tier.Amount <= 0 {
				continue
			}
			count := remaining / tier.Amount
			if count <= 0 {
				continue
			}
			packets[tier.ID] += count * rows
			remaining -= count * tier.Amount
		}
	}
	return packets
}
