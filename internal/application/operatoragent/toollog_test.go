package operatoragent

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func TestToolLogMasksSecretsEverywhere(t *testing.T) {
	var buffer bytes.Buffer
	log := NewToolLog(&buffer, func() time.Time { return time.Unix(0, 0) })
	log.Write("login", "session", "ok", map[string]any{
		"token":        "token-value-1",
		"password":     "password-value-2",
		"passwd":       "passwd-value-3",
		"secret":       "secret-value-4",
		"dsn":          "dsn-value-5",
		"semantic_key": "key-value-6",
		"nested":       map[string]any{"secret": "nested-value-7"},
		"list":         []any{"postgres://alice:hunter2@db/x"},
		"ordinary":     "kept",
	})
	line := buffer.String()
	for _, secret := range []string{"token-value-1", "password-value-2", "passwd-value-3", "secret-value-4", "dsn-value-5", "key-value-6", "nested-value-7", "alice", "hunter2"} {
		if strings.Contains(line, secret) {
			t.Fatalf("log line leaked %q: %s", secret, line)
		}
	}
	if !strings.Contains(line, `"ordinary":"kept"`) {
		t.Fatalf("non-secret detail was lost: %s", line)
	}
	if strings.Count(line, "***") < 7 {
		t.Fatalf("expected masked values: %s", line)
	}
}

func TestToolLogMasksAnAccountsSetPasswordPayload(t *testing.T) {
	var buffer bytes.Buffer
	log := NewToolLog(&buffer, func() time.Time { return time.Unix(0, 0) })
	log.Write("command", "exchange", "ok", map[string]any{
		"body": map[string]any{"payload": map[string]any{"login": "player@example.com", "password": "the-new-secret"}},
	})
	line := buffer.String()
	if strings.Contains(line, "the-new-secret") {
		t.Fatalf("the set_password payload leaked its password: %s", line)
	}
	if !strings.Contains(line, "player@example.com") || !strings.Contains(line, `"password":"***"`) {
		t.Fatalf("the login was lost or the password was not masked: %s", line)
	}
}

func TestMaskStringMasksKeyValueText(t *testing.T) {
	masked := MaskString("password=hunter2 token=abcd&next=1")
	if strings.Contains(masked, "hunter2") || strings.Contains(masked, "abcd") {
		t.Fatalf("key=value leaked: %s", masked)
	}
	if !strings.Contains(masked, "password=***") || !strings.Contains(masked, "token=***") {
		t.Fatalf("key=value not masked: %s", masked)
	}
	if !strings.Contains(masked, "&next=1") {
		t.Fatalf("non-secret text was lost: %s", masked)
	}
}

func TestMaskStringMasksPostgresQueryPassword(t *testing.T) {
	masked := MaskString("postgresql://dbhost/app?password=s3cret&sslmode=require")
	if strings.Contains(masked, "s3cret") {
		t.Fatalf("DSN query password leaked: %s", masked)
	}
	if !strings.Contains(masked, "password=***") || !strings.Contains(masked, "sslmode=require") {
		t.Fatalf("DSN query was not masked correctly: %s", masked)
	}
}

func TestToolLogLineCarriesALevel(t *testing.T) {
	var buffer bytes.Buffer
	log := NewToolLog(&buffer, func() time.Time { return time.Unix(0, 0) })
	log.Write("agent", "exchange", "ok", nil)
	log.Write("agent", "exchange", "refused", nil)
	log.Write("agent", "exchange", "failed", nil)
	levels := []string{`"level":"info"`, `"level":"warn"`, `"level":"error"`}
	for index, line := range strings.Split(strings.TrimSpace(buffer.String()), "\n") {
		if !strings.Contains(line, levels[index]) {
			t.Fatalf("line %d = %s", index, line)
		}
	}
}
