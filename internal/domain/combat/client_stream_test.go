package combat

import (
	"errors"
	"testing"
)

// T45 published first output: the all-12345 seed must stay 0.12701112204657714.
func TestClientStreamFirstValue(t *testing.T) {
	stream := NewClientStreamFromSeed([6]uint32{12345, 12345, 12345, 12345, 12345, 12345})
	first, second := stream.Step()
	if first != 3023790853 || second != 2478282264 || ClientUniform(first, second) != 0.12701112204657714 {
		t.Fatalf("first draw %d/%d %.17g", first, second, ClientUniform(first, second))
	}
	if stream.Draws != 1 || stream.Reseeds != 0 {
		t.Fatalf("counters %d/%d", stream.Draws, stream.Reseeds)
	}
	if err := stream.Reseed(7); err != nil {
		t.Fatal(err)
	}
	if stream.Reseeds != 1 || stream.Draws != 1 {
		t.Fatalf("reseed counters %d/%d", stream.Draws, stream.Reseeds)
	}
	third, fourth := stream.Step()
	if third != 3023790853 || fourth != 1655725443 {
		t.Fatalf("a reseed must not move the MRG state: %d/%d", third, fourth)
	}
}

func TestClientStreamRepairsZeroTriples(t *testing.T) {
	stream := NewClientStreamFromSeed([6]uint32{0, 0, 0, 0, 0, 0})
	first, second := stream.Step()
	if first != 592852 || second != 4294101466 {
		t.Fatalf("zero triple draw %d/%d", first, second)
	}
}

func TestSnapshotAcceptsBothEntropyPolicies(t *testing.T) {
	for _, policy := range []string{EntropyPolicyVersion, ClientEntropyPolicyVersion} {
		snapshot := fixtureSnapshot()
		snapshot.EntropyPolicy = policy
		if _, _, err := snapshot.Canonical(); err != nil {
			t.Fatalf("%s: %v", policy, err)
		}
	}
	snapshot := fixtureSnapshot()
	snapshot.EntropyPolicy = "NO_SUCH_STREAM_V1"
	if err := snapshot.Validate(); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown policy accepted: %v", err)
	}
}
