//go:build linux

package operatoragent

import (
	"bytes"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

func newConfinedTerminalService(t *testing.T, idle time.Duration) (*TerminalService, *bytes.Buffer) {
	t.Helper()
	output := &bytes.Buffer{}
	service := NewTerminalService(NewToolLog(output, time.Now), time.Now)
	service.CommandPath = "/bin/echo"
	service.Environment = []string{"PATH=/usr/bin:/bin", "TERM=xterm-256color"}
	service.IdleTimeout = idle
	t.Cleanup(service.Shutdown)
	return service, output
}

func waitFor(t *testing.T, timeout time.Duration, condition func() bool) bool {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if condition() {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return condition()
}

func readTerminalPrompts(t *testing.T, attachment *TerminalAttachment, output *strings.Builder, want int) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		if strings.Count(output.String(), TerminalPrompt) >= want {
			return
		}
		select {
		case chunk := <-attachment.Chunks:
			output.Write(chunk)
		case <-deadline:
			t.Fatalf("the terminal printed %d prompts, want %d; output:\n%s", strings.Count(output.String(), TerminalPrompt), want, output.String())
		}
	}
}

func sendTerminalLine(t *testing.T, service *TerminalService, id string, attachment *TerminalAttachment, output *strings.Builder, line, expected string) {
	t.Helper()
	prompts := strings.Count(output.String(), TerminalPrompt)
	start := output.Len()
	if err := service.WriteInput("session", id, []byte(line+"\r")); err != nil {
		t.Fatal(err)
	}
	readTerminalPrompts(t, attachment, output, prompts+1)
	if expected != "" && !strings.Contains(output.String()[start:], expected) {
		t.Fatalf("the terminal did not print %q for %q; output:\n%s", expected, line, output.String()[start:])
	}
}

func TestTerminalOpenRefusesNonLoopbackListen(t *testing.T) {
	service, _ := newConfinedTerminalService(t, 0)
	for _, address := range []string{"0.0.0.0:8090", "192.168.1.10:8090", "not-an-address"} {
		_, err := service.Open("session", address)
		var refusal *Refusal
		if !errors.As(err, &refusal) || refusal.Code != CodeTerminalDisabled {
			t.Fatalf("%s: err = %v", address, err)
		}
	}
	if service.ActiveCount() != 0 {
		t.Fatalf("terminals = %d", service.ActiveCount())
	}
}

func TestTerminalRunsOnlyOperatorCommands(t *testing.T) {
	service, _ := newConfinedTerminalService(t, 0)
	opened, err := service.Open("session", "127.0.0.1:8090")
	if err != nil {
		t.Fatal(err)
	}
	attachment, err := service.Attach("session", opened.TerminalID)
	if err != nil {
		t.Fatal(err)
	}
	defer attachment.Release()
	output := &strings.Builder{}
	readTerminalPrompts(t, attachment, output, 1)
	for _, line := range []string{
		"gxb-operator backup list",
		"backup list",
		"combat route status",
		"help",
		"cmd x --reason \"two words\"",
	} {
		expected := strings.TrimPrefix(line, "gxb-operator ")
		expected = strings.ReplaceAll(expected, "\"", "")
		sendTerminalLine(t, service, opened.TerminalID, attachment, output, line, "\r\n"+expected+"\r\n")
	}
	if err := service.Close("session", opened.TerminalID); err != nil {
		t.Fatal(err)
	}
	if service.ActiveCount() != 0 {
		t.Fatalf("terminals after close = %d", service.ActiveCount())
	}
}

func TestTerminalRefusesShellSyntax(t *testing.T) {
	service, _ := newConfinedTerminalService(t, 0)
	opened, err := service.Open("session", "127.0.0.1:8090")
	if err != nil {
		t.Fatal(err)
	}
	attachment, err := service.Attach("session", opened.TerminalID)
	if err != nil {
		t.Fatal(err)
	}
	defer attachment.Release()
	output := &strings.Builder{}
	readTerminalPrompts(t, attachment, output, 1)
	for _, line := range []string{
		"ls",
		"pwd",
		"sh",
		"gxb-operator x | cat",
		"$(id)",
		"echo hi; id",
		"gxb-operator backup list && id",
		"`id`",
		"FOO=bar backup list",
		"cat < /etc/passwd",
		"gxb-operator backup list > out",
		"gxb-operator *",
		"gxb-operator backup list || true",
		"gxb-operator backup list &",
	} {
		sendTerminalLine(t, service, opened.TerminalID, attachment, output, line, TerminalRefusal)
	}
}

func TestTerminalIgnoresTerminalControlSequences(t *testing.T) {
	service, _ := newConfinedTerminalService(t, 0)
	opened, err := service.Open("session", "127.0.0.1:8090")
	if err != nil {
		t.Fatal(err)
	}
	attachment, err := service.Attach("session", opened.TerminalID)
	if err != nil {
		t.Fatal(err)
	}
	defer attachment.Release()
	output := &strings.Builder{}
	readTerminalPrompts(t, attachment, output, 1)
	if err := service.WriteInput("session", opened.TerminalID, []byte("\x1b[A")); err != nil {
		t.Fatal(err)
	}
	sendTerminalLine(t, service, opened.TerminalID, attachment, output, "backup list", "\r\nbackup list\r\n")
	if strings.Contains(output.String(), "[A") {
		t.Fatalf("an arrow-key sequence reached the command line:\n%s", output.String())
	}
}

func TestTerminalHistoryAndClearAreBuiltIns(t *testing.T) {
	service, _ := newConfinedTerminalService(t, 0)
	opened, err := service.Open("session", "127.0.0.1:8090")
	if err != nil {
		t.Fatal(err)
	}
	attachment, err := service.Attach("session", opened.TerminalID)
	if err != nil {
		t.Fatal(err)
	}
	defer attachment.Release()
	output := &strings.Builder{}
	readTerminalPrompts(t, attachment, output, 1)
	sendTerminalLine(t, service, opened.TerminalID, attachment, output, "backup list", "\r\nbackup list\r\n")
	sendTerminalLine(t, service, opened.TerminalID, attachment, output, "history", "1  backup list")
	sendTerminalLine(t, service, opened.TerminalID, attachment, output, "clear", terminalClearScreen)
}

func TestTerminalCommandParsingTable(t *testing.T) {
	allowed := map[string][]string{
		"gxb-operator backup list":        {"backup", "list"},
		"backup list":                     {"backup", "list"},
		"combat route status":             {"combat", "route", "status"},
		"help":                            {"help"},
		"cmd x --reason \"two words\"":    {"cmd", "x", "--reason", "two words"},
		"cmd x --reason 'two words'":      {"cmd", "x", "--reason", "two words"},
		"cmd x --reason two\\ words":      {"cmd", "x", "--reason", "two words"},
		"gxb-operator read a=b":           {"read", "a=b"},
		"cmd x --reason \"fixed (A244)\"": {"cmd", "x", "--reason", "fixed (A244)"},
		"cmd x --reason 'why? (A244)'":    {"cmd", "x", "--reason", "why? (A244)"},
		"cmd x --reason \\(A244\\)":       {"cmd", "x", "--reason", "(A244)"},
	}
	for line, want := range allowed {
		argv, ok := ParseTerminalCommand(line)
		if !ok || strings.Join(argv, "\x00") != strings.Join(want, "\x00") {
			t.Fatalf("%q parsed %v ok=%v, want %v", line, argv, ok, want)
		}
	}
	refused := []string{
		"ls",
		"pwd",
		"sh",
		"gxb-operator x | cat",
		"$(id)",
		"echo hi; id",
		"gxb-operator backup list && id",
		"`id`",
		"FOO=bar backup list",
		"cat < /etc/passwd",
		"gxb-operator backup list > out",
		"gxb-operator *",
		"gxb-operator backup list || true",
		"gxb-operator backup list &",
		"gxb-operator \"unclosed",
		"cmd x --reason \"$HOME\"",
		"cmd x --reason \"`id`\"",
	}
	for _, line := range refused {
		if argv, ok := ParseTerminalCommand(line); ok {
			t.Fatalf("%q parsed as %v; it must be refused", line, argv)
		}
	}
}

func TestTerminalSourceSpawnsNoShell(t *testing.T) {
	contents, err := os.ReadFile("terminal.go")
	if err != nil {
		t.Fatal(err)
	}
	text := string(contents)
	for _, forbidden := range []string{"/bin/sh", "/bin/bash", "sh -c", "bash -c"} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("terminal.go names a shell: %q", forbidden)
		}
	}
}

func TestTerminalIdleTimeoutClosesTheTerminal(t *testing.T) {
	service, _ := newConfinedTerminalService(t, 50*time.Millisecond)
	if _, err := service.Open("session", "127.0.0.1:8090"); err != nil {
		t.Fatal(err)
	}
	if !waitFor(t, 5*time.Second, func() bool { return service.ActiveCount() == 0 }) {
		t.Fatal("the idle terminal was not closed")
	}
}

func TestTerminalCloseIsIdempotent(t *testing.T) {
	service, _ := newConfinedTerminalService(t, 0)
	opened, err := service.Open("session", "127.0.0.1:8090")
	if err != nil {
		t.Fatal(err)
	}
	for attempt := 0; attempt < 2; attempt++ {
		if err := service.Close("session", opened.TerminalID); err != nil {
			t.Fatalf("close %d: %v", attempt, err)
		}
	}
	if err := service.Close("session", "0000000000000000000000000000000000000000000000000000000000000000"); err != nil {
		t.Fatalf("unknown close: %v", err)
	}
}

func TestTerminalCloseSessionEndsOnlyItsOwnersTerminal(t *testing.T) {
	service, output := newConfinedTerminalService(t, 0)
	first, err := service.Open("session-a", "127.0.0.1:8090")
	if err != nil {
		t.Fatal(err)
	}
	second, err := service.Open("session-b", "127.0.0.1:8090")
	if err != nil {
		t.Fatal(err)
	}
	service.CloseSession("session-a", "logout")
	if _, err := service.Attach("session-a", first.TerminalID); err == nil {
		t.Fatal("the logged-out session's terminal survived")
	}
	if err := service.WriteInput("session-b", second.TerminalID, []byte("backup list\r")); err != nil {
		t.Fatalf("another session's terminal was closed: %v", err)
	}
	if service.ActiveCount() != 1 {
		t.Fatalf("terminals = %d", service.ActiveCount())
	}
	if !strings.Contains(output.String(), `"reason":"logout"`) {
		t.Fatalf("the close reason was not logged: %s", output.String())
	}
}

func TestTerminalCloseAllEndsEveryTerminal(t *testing.T) {
	service, _ := newConfinedTerminalService(t, 0)
	for _, token := range []string{"session-a", "session-b"} {
		if _, err := service.Open(token, "127.0.0.1:8090"); err != nil {
			t.Fatal(err)
		}
	}
	service.CloseAll("password changed")
	if service.ActiveCount() != 0 {
		t.Fatalf("terminals = %d", service.ActiveCount())
	}
}

func TestTerminalIsOnePerSessionAndAtMostThree(t *testing.T) {
	service, _ := newConfinedTerminalService(t, 0)
	first, err := service.Open("session-a", "127.0.0.1:8090")
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.Open("session-a", "127.0.0.1:8090")
	var refusal *Refusal
	if !errors.As(err, &refusal) || refusal.Code != CodeTerminalExists {
		t.Fatalf("second open on one session: %v", err)
	}
	for _, token := range []string{"session-b", "session-c"} {
		if _, err := service.Open(token, "127.0.0.1:8090"); err != nil {
			t.Fatal(err)
		}
	}
	_, err = service.Open("session-d", "127.0.0.1:8090")
	if !errors.As(err, &refusal) || refusal.Code != CodeTerminalLimit {
		t.Fatalf("fourth open: %v", err)
	}
	if err := service.Close("session-a", first.TerminalID); err != nil {
		t.Fatal(err)
	}
}

func TestTerminalEnvironmentRemovesSecrets(t *testing.T) {
	environment := TerminalEnvironment([]string{
		"PATH=/usr/bin",
		"HOME=/home/operator",
		"TERM=old",
		"PGPASSWORD=secret",
		"GXB_DATABASE_DSN=postgres://user:pass@host/db",
		"API_KEY=secret",
		"AWS_ACCESS_KEY_ID=secret",
		"SAFE_VAR=kept",
	})
	joined := strings.Join(environment, "\n")
	for _, forbidden := range []string{"PGPASSWORD", "GXB_DATABASE_DSN", "API_KEY", "AWS_ACCESS_KEY_ID", "TERM=old"} {
		if strings.Contains(joined, forbidden) {
			t.Fatalf("the environment kept %s:\n%s", forbidden, joined)
		}
	}
	for _, required := range []string{"PATH=/usr/bin", "HOME=/home/operator", "SAFE_VAR=kept", "TERM=xterm-256color"} {
		if !strings.Contains(joined, required) {
			t.Fatalf("the environment lost %s:\n%s", required, joined)
		}
	}
}
