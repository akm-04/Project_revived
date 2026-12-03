package testsupport

import (
	"context"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
)

func TestStatementCounterResetAndCount(t *testing.T) {
	var counter StatementCounter
	counter.TraceQueryStart(context.Background(), nil, pgx.TraceQueryStartData{SQL: "SELECT 1"})
	counter.TraceQueryStart(context.Background(), nil, pgx.TraceQueryStartData{SQL: "SELECT 2"})
	if got := counter.Count(); got != 2 {
		t.Fatalf("count = %d, want 2", got)
	}
	counter.Reset()
	if got := counter.Count(); got != 0 {
		t.Fatalf("count after reset = %d, want 0", got)
	}
	counter.TraceQueryStart(context.Background(), nil, pgx.TraceQueryStartData{SQL: "SELECT 3"})
	if got := counter.Count(); got != 1 {
		t.Fatalf("count after a second start = %d, want 1", got)
	}
}

func TestStatementCounterCountsConcurrentStarts(t *testing.T) {
	var counter StatementCounter
	var wait sync.WaitGroup
	for index := 0; index < 100; index++ {
		wait.Add(1)
		go func() {
			defer wait.Done()
			counter.TraceQueryStart(context.Background(), nil, pgx.TraceQueryStartData{SQL: "SELECT 1"})
		}()
	}
	wait.Wait()
	if got := counter.Count(); got != 100 {
		t.Fatalf("concurrent count = %d, want 100", got)
	}
}
