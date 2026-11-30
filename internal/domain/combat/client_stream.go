package combat

import (
	"encoding/binary"
	"errors"
)

// ClientStreamDomain separates the client stream seed from the legacy counter
// root: H = HMAC-SHA256(root, ClientStreamDomain) (CLIENT_BATTLE_ROUTE_V3
// ruling 13).
const ClientStreamDomain = "gxb-combat/client-stream/v1"

const (
	mrgModulus1 int64 = 4294967087
	mrgModulus2 int64 = 4294944443
	mrgA12      int64 = 1403580
	mrgA13      int64 = -810728
	mrgA21      int64 = 527612
	mrgA23      int64 = -1370589
)

// ErrStreamArgument is the client stream adapter's refusal code: the call drew
// nothing and counted nothing (CLIENT_BATTLE_ROUTE_V3 ruling 13).
var ErrStreamArgument = errors.New("COMBAT_STREAM_ARGUMENT")

// ClientStream is the attempt-local MRG32K3A generator behind math.random for
// MRG32K3A_CLIENT_V1. Its state is two three-word L'Ecuyer recurrences ordered
// oldest to newest; every intermediate stays below 2^53.
type ClientStream struct {
	seed  [6]uint32
	state [6]int64
	// Draws counts output steps; Reseeds counts accepted randomseed calls.
	Draws   uint64
	Reseeds uint64
}

// ClientSeed derives the six big-endian words a client attempt is seeded with.
func ClientSeed(root [32]byte) [6]uint32 {
	digest := mac(root[:], []byte(ClientStreamDomain))
	words := [6]uint32{}
	for index := range words {
		words[index] = binary.BigEndian.Uint32(digest[index*4:])
	}
	return words
}

// NewClientStream seeds an attempt stream from its entropy root.
func NewClientStream(root [32]byte) *ClientStream {
	return NewClientStreamFromSeed(ClientSeed(root))
}

// NewClientStreamFromSeed seeds the generator from the six words frozen in a
// job; the client engine applies the same reduction and zero repair.
func NewClientStreamFromSeed(seed [6]uint32) *ClientStream {
	stream := &ClientStream{seed: seed}
	for index := 0; index < 3; index++ {
		stream.state[index] = int64(seed[index]) % mrgModulus1
	}
	for index := 3; index < 6; index++ {
		stream.state[index] = int64(seed[index]) % mrgModulus2
	}
	if stream.state[0] == 0 && stream.state[1] == 0 && stream.state[2] == 0 {
		stream.state[0], stream.state[1], stream.state[2] = 1, 1, 1
	}
	if stream.state[3] == 0 && stream.state[4] == 0 && stream.state[5] == 0 {
		stream.state[3], stream.state[4], stream.state[5] = 1, 1, 1
	}
	return stream
}

// Seed returns the six words this stream was seeded with.
func (s *ClientStream) Seed() [6]uint32 { return s.seed }

// Step advances one MRG32K3A draw and returns the two recurrence outputs.
func (s *ClientStream) Step() (uint32, uint32) {
	first := (mrgA12*s.state[1] + mrgA13*s.state[0]) % mrgModulus1
	if first < 0 {
		first += mrgModulus1
	}
	second := (mrgA21*s.state[5] + mrgA23*s.state[3]) % mrgModulus2
	if second < 0 {
		second += mrgModulus2
	}
	s.state = [6]int64{s.state[1], s.state[2], first, s.state[4], s.state[5], second}
	s.Draws++
	return uint32(first), uint32(second)
}

// Float is math.random(): the standard MRG32K3A output in (0,1).
func (s *ClientStream) Float() float64 {
	first, second := s.Step()
	return ClientUniform(first, second)
}

// ClientUniform maps one MRG32K3A draw to its output in (0,1); the client
// engine exports the same mapping.
func ClientUniform(first, second uint32) float64 {
	numerator := int64(first) - int64(second)
	if numerator <= 0 {
		numerator += mrgModulus1
	}
	return float64(numerator) / float64(mrgModulus1+1)
}

// Random is math.random(n): 1 + floor(u*n) for an exact integer 1 <= n <= 2^31.
// Validation runs before the draw, so a refused call consumes nothing.
func (s *ClientStream) Random(high float64) (int64, error) {
	n, ok := exactInteger(high)
	if !ok || n < 1 || n > 1<<31 {
		return 0, ErrStreamArgument
	}
	return 1 + int64(s.Float()*float64(n)), nil
}

// Range is math.random(m,n): m + floor(u*(n-m+1)) with exact integer endpoints
// of magnitude at most 2^53-1 and an interval narrower than 2^31.
func (s *ClientStream) Range(low, high float64) (int64, error) {
	a, okA := exactInteger(low)
	b, okB := exactInteger(high)
	if !okA || !okB || b < a || b-a >= 1<<31 {
		return 0, ErrStreamArgument
	}
	return a + int64(s.Float()*float64(b-a+1)), nil
}

// Reseed validates math.randomseed like the legacy adapter, counts the call and
// otherwise ignores it (ruling 13: a valid reseed never moves the MRG state).
func (s *ClientStream) Reseed(seed float64) error {
	if _, ok := exactInteger(seed); !ok {
		return ErrStreamArgument
	}
	s.Reseeds++
	return nil
}
