package gmquestion

import (
	"strings"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/ids"
)

func TestQuestionPreservesTextAndRejectsInvalidFacts(t *testing.T) {
	operation, err := ids.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	original := Question{Operation: operation, Player: 125001, Server: 1, Message: "  Need help 世界  ", AskedAt: time.Unix(100, 0).UTC()}
	if err := original.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"empty", "space", "nul", "bad-utf8", "too-long", "foreign-server", "zero-id", "zero-time"} {
		t.Run(name, func(t *testing.T) {
			question := original
			switch name {
			case "empty":
				question.Message = ""
			case "space":
				question.Message = " \n\t"
			case "nul":
				question.Message = "a\x00b"
			case "bad-utf8":
				question.Message = string([]byte{255})
			case "too-long":
				question.Message = strings.Repeat("a", MaxMessageBytes+1)
			case "foreign-server":
				question.Server = identity.LogicalServerID(2)
			case "zero-id":
				question.Operation = ids.UUID{}
			case "zero-time":
				question.AskedAt = time.Time{}
			}
			if question.Validate() == nil {
				t.Fatal("invalid question accepted", name)
			}
		})
	}
	original.Message = strings.Repeat("a", MaxMessageBytes)
	if err := original.Validate(); err != nil {
		t.Fatal("maximum valid message refused", err)
	}
}

func TestAnswerAndCatcherSettingRejectInvalidFacts(t *testing.T) {
	operation, err := ids.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	answer := Answer{Question: operation, Message: "  answer 世界  ", AnsweredAt: time.Unix(100, 0).UTC(), Command: "answer-key"}
	if err := answer.Validate(); err != nil {
		t.Fatal(err)
	}
	for name, invalid := range map[string]Answer{
		"zero-question": {Message: "answer", AnsweredAt: time.Unix(100, 0).UTC(), Command: "key"},
		"zero-answer":   {},
	} {
		if invalid.Validate() == nil {
			t.Fatal("invalid answer accepted", name)
		}
	}
	for _, message := range []string{"", " \n\t", "a\x00b", string([]byte{255}), strings.Repeat("a", MaxAnswerBytes+1)} {
		changed := answer
		changed.Message = message
		if changed.Validate() == nil {
			t.Fatal("invalid answer text accepted", message)
		}
	}
	for _, command := range []string{"", strings.Repeat("a", 129)} {
		changed := answer
		changed.Command = command
		if changed.Validate() == nil {
			t.Fatal("invalid answer command accepted", command)
		}
	}

	setting := CatcherSetting{Mode: ModeOff, UpdatedAt: time.Unix(100, 0).UTC(), Command: "factory"}
	if err := setting.Validate(); err != nil {
		t.Fatal(err)
	}
	setting = CatcherSetting{Mode: ModeAllowList, AllowedUIDs: []string{"uid-b", "uid-a"}, UpdatedAt: time.Unix(100, 0).UTC(), Command: "key"}
	if err := setting.Validate(); err != nil {
		t.Fatal(err)
	}
	if !setting.Allows("uid-a") || setting.Allows("uid-c") {
		t.Fatal("allow-list matching")
	}
	everyone := CatcherSetting{Mode: ModeEveryone, UpdatedAt: time.Unix(100, 0).UTC(), Command: "key"}
	if !everyone.Allows("anyone") {
		t.Fatal("everyone must serve every account")
	}
	for name, invalid := range map[string]CatcherSetting{
		"unknown-mode":    {Mode: "sometimes", UpdatedAt: time.Unix(100, 0).UTC(), Command: "key"},
		"allow-empty":     {Mode: ModeAllowList, UpdatedAt: time.Unix(100, 0).UTC(), Command: "key"},
		"off-with-uid":    {Mode: ModeOff, AllowedUIDs: []string{"uid"}, UpdatedAt: time.Unix(100, 0).UTC(), Command: "key"},
		"duplicate-uid":   {Mode: ModeAllowList, AllowedUIDs: []string{"uid", "uid"}, UpdatedAt: time.Unix(100, 0).UTC(), Command: "key"},
		"blank-uid":       {Mode: ModeAllowList, AllowedUIDs: []string{" "}, UpdatedAt: time.Unix(100, 0).UTC(), Command: "key"},
		"zero-time":       {Mode: ModeOff, Command: "key"},
		"missing-command": {Mode: ModeOff, UpdatedAt: time.Unix(100, 0).UTC()},
	} {
		if invalid.Validate() == nil {
			t.Fatal("invalid catcher setting accepted", name)
		}
	}
}
