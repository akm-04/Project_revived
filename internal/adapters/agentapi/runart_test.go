package agentapi

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gxb.local/backend/v2/internal/application/operatormedia"
)

func encodeTestPNG(t *testing.T, width, height int) []byte {
	t.Helper()
	canvas := image.NewNRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			canvas.SetNRGBA(x, y, color.NRGBA{R: uint8(x), G: uint8(y), B: 7, A: 255})
		}
	}
	var buffer bytes.Buffer
	if err := png.Encode(&buffer, canvas); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func TestRunArtPathAllowList(t *testing.T) {
	allowed := []string{
		"images/home_card/40002219.png",
		"windows/activities/1149/1149_bg.png",
		"windows/activities/1149/1149.plist",
		"images/activities/1149.png",
		"images/activities/1149_0.png",
		"fonts/main_font.ttf",
	}
	for _, relative := range allowed {
		if !runArtPathAllowed(relative) {
			t.Fatalf("%s is refused", relative)
		}
	}
	refused := []string{
		"",
		"/etc/passwd",
		"images/home_card/../secret.png",
		"images/home_card/40002219.jpg",
		"images/home_card/sub/40002219.png",
		"windows/activities/1148/1148_bg.png",
		"windows/activities/1149/../../app/main.lua",
		"images/activities/1148.png",
		"fonts/other.ttf",
		"app/main.lua",
	}
	for _, relative := range refused {
		if runArtPathAllowed(relative) {
			t.Fatalf("%s is allowed", relative)
		}
	}
}

func TestRunResRouteServesOnlyTheAllowList(t *testing.T) {
	handler, session := newGUIResHandler(t)
	roots, err := handler.resRoots()
	if err != nil {
		t.Fatal(err)
	}
	resRoot := roots[0]
	write := func(relative string, content []byte) {
		target := filepath.Join(resRoot, "web", filepath.FromSlash(relative))
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	picture := encodeTestPNG(t, 8, 8)
	write("images/home_card/40002219.png", picture)
	write("fonts/main_font.ttf", []byte("font"))
	write("windows/activities/1149/1149.plist", []byte("<plist/>"))
	for _, testCase := range []struct {
		path        string
		status      int
		contentType string
	}{
		{"/agent/v1/eventsrun/res/images/home_card/40002219.png", http.StatusOK, "image/png"},
		{"/agent/v1/eventsrun/res/fonts/main_font.ttf", http.StatusOK, "font/ttf"},
		{"/agent/v1/eventsrun/res/windows/activities/1149/1149.plist", http.StatusOK, "application/xml"},
		{"/agent/v1/eventsrun/res/app/main.lua", http.StatusBadRequest, ""},
		{"/agent/v1/eventsrun/res/images/home_card/../secret.png", http.StatusBadRequest, ""},
		{"/agent/v1/eventsrun/res/images/home_card/40000000.png", http.StatusNotFound, ""},
	} {
		recorder := serveAgent(handler, http.MethodGet, testCase.path, session, "")
		if recorder.Code != testCase.status {
			t.Fatalf("%s: status = %d, want %d", testCase.path, recorder.Code, testCase.status)
		}
		if testCase.contentType != "" && recorder.Header().Get("Content-Type") != testCase.contentType {
			t.Fatalf("%s: content type = %q", testCase.path, recorder.Header().Get("Content-Type"))
		}
	}
}

func TestRunProbeEnrichesTheForwardedPayload(t *testing.T) {
	handler, recorder, session := newForwardingHandler(t)
	otaRoot := t.TempDir()
	resRoot := t.TempDir()
	settings, err := json.Marshal(map[string]any{"lazy_fetch": "auto", "res_path": resRoot})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(otaRoot, "settings.json"), settings, 0o600); err != nil {
		t.Fatal(err)
	}
	handler.OTARoot = otaRoot
	mediaPath := t.TempDir()
	handler.Media = &operatormedia.Service{MediaPath: mediaPath}
	mediaName := "0123456789abcdef.png"
	if err := os.WriteFile(filepath.Join(mediaPath, mediaName), encodeTestPNG(t, 832, 661), 0o600); err != nil {
		t.Fatal(err)
	}
	background := filepath.Join(resRoot, "web", "windows", "activities", "1149", "1149_bg.png")
	if err := os.MkdirAll(filepath.Dir(background), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(background, encodeTestPNG(t, 1280, 720), 0o600); err != nil {
		t.Fatal(err)
	}
	payload := map[string]any{
		"definition": map[string]any{
			"template": "skin_consume_pair", "activity_id": 1149, "name": "Probe",
			"rows":   []any{},
			"labels": map[string]any{"left": "a", "mid": "b", "right": "c"},
			"art": map[string]any{
				"background":   map[string]any{"path": "windows/activities/1149/1149_bg.png"},
				"left":         map[string]any{"media": mediaName},
				"right":        map[string]any{"media": mediaName},
				"tab":          map[string]any{"media": mediaName},
				"selected_tab": map[string]any{"media": mediaName},
			},
		},
	}
	body, err := json.Marshal(map[string]any{"reason": "probe", "semantic_key": "probe-key", "payload": payload})
	if err != nil {
		t.Fatal(err)
	}
	serveAgent(handler, http.MethodPost, "/agent/v1/commands/events.run.validate", session, string(body))
	forwarded := struct {
		Payload struct {
			ArtProbe map[string]runArtProbe `json:"art_probe"`
		} `json:"payload"`
	}{}
	if err := json.Unmarshal(recorder.body, &forwarded); err != nil {
		t.Fatalf("forwarded body: %v: %s", err, recorder.body)
	}
	backgroundProbe, found := forwarded.Payload.ArtProbe["background"]
	if !found || !backgroundProbe.Decoded || backgroundProbe.Width != 1280 || backgroundProbe.Height != 720 || len(backgroundProbe.SHA256) != 64 {
		t.Fatalf("background probe = %+v", backgroundProbe)
	}
	leftProbe, found := forwarded.Payload.ArtProbe["left"]
	if !found || !leftProbe.Decoded || leftProbe.Width != 832 || leftProbe.Height != 661 {
		t.Fatalf("left probe = %+v", leftProbe)
	}
	if !strings.HasPrefix(string(recorder.body), "{") {
		t.Fatalf("forwarded body is not JSON: %s", recorder.body)
	}
}

func TestRunProbeLeavesOtherCommandsAlone(t *testing.T) {
	handler, recorder, session := newForwardingHandler(t)
	body := `{"reason":"x","semantic_key":"y","payload":{"activity_id":1149}}`
	serveAgent(handler, http.MethodPost, "/agent/v1/commands/events.schedule", session, body)
	if string(recorder.body) == "" {
		t.Fatal("the command was not forwarded")
	}
	if strings.Contains(string(recorder.body), "art_probe") {
		t.Fatal("a non-run command gained an art probe")
	}
}

func TestProbeRunPayloadLeavesCodeOnlyMarketUntouched(t *testing.T) {
	handler := Handler{}
	input := json.RawMessage(`{"definition":{"template":"academy_market","activity_id":1185,"name":"Academy Supermarket","market_rows":[{"id":1,"item_id":50005021,"name":"Snow Shoveler","num":1,"price":4388,"personal_limit":1,"allserver_limit":-1}]}}`)
	output, err := handler.probeRunPayload("events.run.validate", input)
	if err != nil {
		t.Fatalf("probe: %v", err)
	}
	if string(output) != string(input) {
		t.Fatalf("code-only payload changed:\n got %s\nwant %s", output, input)
	}
}
