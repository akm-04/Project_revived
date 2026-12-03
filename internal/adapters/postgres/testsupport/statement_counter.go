// Package testsupport provides test-only helpers for the PostgreSQL adapter.
// It sits under the adapter boundary so a native test can observe statements
// without importing the driver itself.
package testsupport

import (
	"context"
	"sync"

	"github.com/jackc/pgx/v5"
)

// StatementCounter counts the statements one pooled connection sends. It is a
// pgx.QueryTracer, so the pool's own connections report through it.
type StatementCounter struct {
	mutex sync.Mutex
	total int
	bySQL map[string]int
}

// TraceQueryStart records one statement before it is sent.
func (counter *StatementCounter) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	counter.mutex.Lock()
	counter.total++
	if counter.bySQL == nil {
		counter.bySQL = map[string]int{}
	}
	counter.bySQL[data.SQL]++
	counter.mutex.Unlock()
	return ctx
}

// TraceQueryEnd satisfies pgx.QueryTracer; the start already counted.
func (*StatementCounter) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {
}

// Reset clears the count for the next measured route.
func (counter *StatementCounter) Reset() {
	counter.mutex.Lock()
	counter.total, counter.bySQL = 0, map[string]int{}
	counter.mutex.Unlock()
}

// Count returns the statements recorded since the last Reset.
func (counter *StatementCounter) Count() int {
	counter.mutex.Lock()
	defer counter.mutex.Unlock()
	return counter.total
}
