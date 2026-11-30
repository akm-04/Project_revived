package replayschema

import (
	"os"
	"testing"
)

func BenchmarkValidateLargestFixture(b *testing.B) {
	raw, err := os.ReadFile(largestFixture)
	if err != nil {
		b.Fatalf("read %s: %v", largestFixture, err)
	}
	if err := Validate(raw); err != nil {
		b.Fatalf("largest fixture is invalid: %v", err)
	}
	b.SetBytes(int64(len(raw)))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if err := Validate(raw); err != nil {
			b.Fatalf("validate: %v", err)
		}
	}
}
