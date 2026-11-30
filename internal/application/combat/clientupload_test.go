package combat

import (
	"errors"
	"testing"

	d "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/foundation/ids"
)

func uploadAttemptID(t *testing.T) ids.UUID {
	t.Helper()
	id, err := ids.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestClientUploadValidate(t *testing.T) {
	attempt := uploadAttemptID(t)
	report := []byte(`{"fighter":{}}`)
	valid := ClientUpload{AttemptID: attempt, EngineABI: "GXB_CLIENT_ENGINE_V1", CorpusID: "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789",
		EngineMS: 1200, Result: ClientUploadUploaded, Outcome: d.Outcome{Star: 3, Frames: 2147483647, ReportError: true}, Report: report, Draws: 10, Reseeds: 2}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid upload refused: %v", err)
	}
	declined := ClientUpload{AttemptID: attempt, EngineABI: "GXB_CLIENT_ENGINE_V1", CorpusID: valid.CorpusID, EngineMS: 0,
		Result: ClientUploadDeclined, DeclineReason: d.DeclineTimeout}
	if err := declined.Validate(); err != nil {
		t.Fatalf("valid decline refused: %v", err)
	}
	cases := []struct {
		name   string
		mutate func(*ClientUpload)
	}{
		{"missing attempt", func(u *ClientUpload) { u.AttemptID = ids.UUID{} }},
		{"short corpus", func(u *ClientUpload) { u.CorpusID = "abc" }},
		{"negative engine ms", func(u *ClientUpload) { u.EngineMS = -1 }},
		{"engine ms beyond the job bound", func(u *ClientUpload) { u.EngineMS = d.MaxClientJobEngineMS + 1 }},
		{"star above three", func(u *ClientUpload) { u.Outcome.Star = 4 }},
		{"negative star", func(u *ClientUpload) { u.Outcome.Star = -1 }},
		{"negative frames", func(u *ClientUpload) { u.Outcome.Frames = -1 }},
		{"frames beyond the counter bound", func(u *ClientUpload) { u.Outcome.Frames = maxClientUploadCounter + 1 }},
		{"draws beyond the counter bound", func(u *ClientUpload) { u.Draws = maxClientUploadCounter + 1 }},
		{"reseeds beyond the counter bound", func(u *ClientUpload) { u.Reseeds = maxClientUploadCounter + 1 }},
		{"unknown result", func(u *ClientUpload) { u.Result = "GUESSED" }},
		{"uploaded with a decline reason", func(u *ClientUpload) { u.DeclineReason = d.DeclineTimeout }},
		{"declined with a report", func(u *ClientUpload) { *u = declined; u.Report = report }},
		{"declined with an outcome", func(u *ClientUpload) { *u = declined; u.Outcome = d.Outcome{Star: 1} }},
		{"declined with draws", func(u *ClientUpload) { *u = declined; u.Draws = 1 }},
		{"declined with reseeds", func(u *ClientUpload) { *u = declined; u.Reseeds = 1 }},
		{"declined without a reason", func(u *ClientUpload) { *u = declined; u.DeclineReason = "" }},
		{"declined with an unknown reason", func(u *ClientUpload) { *u = declined; u.DeclineReason = "GUESSED" }},
	}
	for _, testCase := range cases {
		upload := valid
		testCase.mutate(&upload)
		if err := upload.Validate(); !errors.Is(err, ErrClientBattleInvalid) {
			t.Fatalf("%s: got %v", testCase.name, err)
		}
	}
}
