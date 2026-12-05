package workplace

import (
	"context"
	"testing"
	"time"
)

func TestSalaryMultiplierLargestWins(t *testing.T) {
	hooks := []SalaryHook{{Scope: "normal_award", Multiplier: 2}, {Scope: "normal_award", Multiplier: 3}, {Scope: "chest_award", Multiplier: 9}}
	if got := salaryMultiplier(hooks, "normal_award"); got != 3 {
		t.Fatalf("multiplier = %d, want 3", got)
	}
	if got := salaryMultiplier(nil, "normal_award"); got != 1 {
		t.Fatalf("default multiplier = %d, want 1", got)
	}
}

func TestSalaryQuantityMultiplierNilProviderDefaultsToIdentity(t *testing.T) {
	multiplier, err := (Mode{}).salaryQuantityMultiplier(context.Background(), nil, 7, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if multiplier != 1 {
		t.Fatalf("multiplier = %d, want 1", multiplier)
	}
}
