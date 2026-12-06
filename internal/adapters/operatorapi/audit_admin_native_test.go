//go:build postgres

package operatorapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"testing"
	"time"

	pg "gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/auditstore"
	"gxb.local/backend/v2/internal/application/operator"
	"gxb.local/backend/v2/internal/foundation/audit"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/tx"
)

func adminAuditPool(t *testing.T) *pg.Pool {
	t.Helper()
	dsn := os.Getenv("GXB_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("GXB_POSTGRES_DSN required (ops/testing/fresh_db.sh t0104_audit)")
	}
	pool, err := pg.Open(context.Background(), dsn, pg.PoolSettings{MaxConns: 4, MaxConnLifetime: time.Hour, MaxConnIdleTime: time.Minute, HealthCheckPeriod: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func adminAuditEvent(t *testing.T, actor, correlation string) audit.Event {
	t.Helper()
	return audit.Event{
		OccurredAt:    time.Now().UTC().Truncate(time.Microsecond),
		ActorKind:     "AdminOperator",
		ActorID:       actor,
		Action:        "identity.session.revoke",
		TargetKind:    "session",
		TargetKey:     "00000000-0000-0000-0000-000000000001",
		Outcome:       "SUCCEEDED",
		CorrelationID: correlation,
		PolicyVersion: "gxb.identity.session-revoke.v1",
	}
}

func insertAdminAuditEvent(t *testing.T, pool *pg.Pool, event audit.Event) {
	t.Helper()
	transaction, err := pool.Begin(context.Background(), tx.Options{Isolation: tx.ReadCommitted})
	if err != nil {
		t.Fatal(err)
	}
	if err = (auditstore.Store{}).InsertTx(context.Background(), transaction, event); err != nil {
		t.Fatal(err)
	}
	if err = transaction.Commit(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestAuditReadListsTheAdminTrailBesideTheCommandBus(t *testing.T) {
	pool := adminAuditPool(t)
	handler := nativeHandler(t, pool, t.TempDir())
	unique, err := ids.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	actor := "native-admin-" + unique.String()
	firstCorrelation := actor + "-first"
	secondCorrelation := actor + "-second"
	insertAdminAuditEvent(t, pool, adminAuditEvent(t, actor, firstCorrelation))
	insertAdminAuditEvent(t, pool, adminAuditEvent(t, actor, secondCorrelation))

	commandKey := "admin-audit-" + unique.String()
	if _, err = pool.Raw().Exec(context.Background(), `INSERT INTO operator_commands(
		semantic_key,module_command,payload_sha256,principal,role,scope,reason,state,result_json,created_at,finished_at)
		VALUES($1,'admin_audit.test',$2,'root','root','global','native audit','APPLIED','{}'::jsonb,now(),now())`,
		commandKey, nativeSHA); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, cleanupErr := pool.Raw().Exec(context.Background(), `DELETE FROM operator_commands WHERE semantic_key=$1`, commandKey); cleanupErr != nil {
			t.Errorf("cleanup command: %v", cleanupErr)
		}
	})

	commands := nativeGet(t, handler, "/operator/v1/reads/operator.audit.list?source=commands&module=admin_audit.test&limit=10")
	if commands.Code != http.StatusOK {
		t.Fatalf("commands page: %d %s", commands.Code, commands.Body)
	}
	var commandPage struct {
		Commands    []operator.Record     `json:"commands"`
		AdminEvents []operator.AdminEvent `json:"admin_events"`
	}
	if err = json.Unmarshal(commands.Body.Bytes(), &commandPage); err != nil {
		t.Fatal(err)
	}
	if len(commandPage.Commands) != 1 || commandPage.Commands[0].SemanticKey != commandKey || commandPage.AdminEvents != nil {
		t.Fatalf("commands page=%s", commands.Body)
	}

	admin := nativeGet(t, handler, "/operator/v1/reads/operator.audit.list?source=admin&principal="+actor+"&limit=1")
	if admin.Code != http.StatusOK {
		t.Fatalf("admin page: %d %s", admin.Code, admin.Body)
	}
	var adminPage struct {
		AdminEvents []operator.AdminEvent `json:"admin_events"`
		NextCursor  string                `json:"next_cursor"`
	}
	if err = json.Unmarshal(admin.Body.Bytes(), &adminPage); err != nil {
		t.Fatal(err)
	}
	if len(adminPage.AdminEvents) != 1 || adminPage.AdminEvents[0].CorrelationID != secondCorrelation || adminPage.NextCursor == "" {
		t.Fatalf("admin first page=%s", admin.Body)
	}
	if adminPage.AdminEvents[0].ActorID != actor || adminPage.AdminEvents[0].Outcome != "SUCCEEDED" || adminPage.AdminEvents[0].RecordedAt.IsZero() {
		t.Fatalf("admin row=%#v", adminPage.AdminEvents[0])
	}

	next := nativeGet(t, handler, "/operator/v1/reads/operator.audit.list?source=admin&principal="+actor+"&limit=1&cursor="+adminPage.NextCursor)
	if next.Code != http.StatusOK {
		t.Fatalf("admin second page: %d %s", next.Code, next.Body)
	}
	var nextPage struct {
		AdminEvents []operator.AdminEvent `json:"admin_events"`
		NextCursor  string                `json:"next_cursor"`
	}
	if err = json.Unmarshal(next.Body.Bytes(), &nextPage); err != nil {
		t.Fatal(err)
	}
	if len(nextPage.AdminEvents) != 1 || nextPage.AdminEvents[0].CorrelationID != firstCorrelation || nextPage.NextCursor != "" {
		t.Fatalf("admin second page=%s", next.Body)
	}
}
