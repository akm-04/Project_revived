package combat

import "regexp"

// MaxBattleHeaderBytes bounds one X-GXB-Battle header value
// (CLIENT_BATTLE_ROUTE_V3 ruling 3).
const MaxBattleHeaderBytes = 96

// battleHeaderPattern is the complete ruling-3 grammar. The corpus id is
// lowercase hex on purpose: uppercase hex is a different declaration.
var battleHeaderPattern = regexp.MustCompile("^(GXB_CLIENT_ENGINE_V[0-9]{1,4});([0-9a-f]{64})$")

// ParseBattleHeader reads the raw X-GXB-Battle header values of one stock
// request. It returns the declared engine ABI and corpus id only for exactly
// one value of at most 96 bytes that matches the complete ruling-3 grammar.
// Missing, duplicate, oversized and malformed values all mean ok=false, which
// is SERVER: the header is a capability declaration, not attestation, and the
// parser never guesses an intended value.
func ParseBattleHeader(values []string) (engineABI string, corpusID string, ok bool) {
	if len(values) != 1 {
		return "", "", false
	}
	value := values[0]
	if len(value) > MaxBattleHeaderBytes {
		return "", "", false
	}
	match := battleHeaderPattern.FindStringSubmatch(value)
	if match == nil {
		return "", "", false
	}
	return match[1], match[2], true
}
