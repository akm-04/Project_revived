package agentapi

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"image/png"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"

	"gxb.local/backend/v2/internal/application/operatoragent"
	"gxb.local/backend/v2/internal/domain/events/skinrun"
)

const runResPrefix = "/agent/v1/eventsrun/res/"

// maxRunArtBytes bounds one composer read; a home card is far smaller.
const maxRunArtBytes = 8 << 20

// runCommandNames are the two commands whose art references the agent probes.
var runCommandNames = map[string]struct{}{
	"events.run.validate": {},
	"events.run.stage":    {},
}

var errRunPathRefused = errors.New("the res path is not on the run art allow-list")

// runArtPathAllowed is the composer's read allow-list: the home-card portraits,
// the 1149 page folder, the 1149 tab pair and the one font. Anything else,
// including a traversal, is refused.
func runArtPathAllowed(relative string) bool {
	return skinrun.ResPathAllowed(relative, skinrun.ActivitySkinConsume)
}

// runResFile reads one allow-listed file from the configured res tree. The
// plain root and the res/web alias are both tried, and a symlink that leaves
// the root is refused, exactly like the existing picture route.
func (handler Handler) runResFile(relative string) ([]byte, error) {
	if !runArtPathAllowed(relative) {
		return nil, errRunPathRefused
	}
	roots, err := handler.resRoots()
	if err != nil {
		return nil, err
	}
	for _, root := range roots {
		for _, base := range []string{root, filepath.Join(root, "web")} {
			candidate, resolveErr := filepath.EvalSymlinks(filepath.Join(base, filepath.FromSlash(relative)))
			if resolveErr != nil || !withinResRoot(candidate, root) {
				continue
			}
			info, statErr := os.Stat(candidate)
			if statErr != nil || !info.Mode().IsRegular() || info.Size() > maxRunArtBytes {
				continue
			}
			return os.ReadFile(candidate)
		}
	}
	return nil, os.ErrNotExist
}

func (handler Handler) runMediaFile(name string) ([]byte, error) {
	if handler.Media == nil {
		return nil, errors.New("the media folder is not configured")
	}
	filePath, err := handler.Media.FilePath(name)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(filePath)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxRunArtBytes {
		return nil, errors.New("the picture is missing or too large")
	}
	return os.ReadFile(filePath)
}

// runArtProbe is the art_probe entry events.run.* take.
type runArtProbe struct {
	SHA256  string `json:"sha256"`
	Width   int    `json:"width"`
	Height  int    `json:"height"`
	Decoded bool   `json:"decoded"`
}

// probeRunPayload fills the art probes of one events.run.validate/stage
// command from the operator media folder and the res tree. It only reports
// file facts; the backend still applies every rule.
func (handler Handler) probeRunPayload(name string, payload json.RawMessage) (json.RawMessage, error) {
	if _, found := runCommandNames[name]; !found || len(payload) == 0 {
		return payload, nil
	}
	var request struct {
		Definition skinrun.Definition `json:"definition"`
	}
	if err := json.Unmarshal(payload, &request); err != nil {
		// The backend's strict decoder owns the diagnostic.
		return payload, nil
	}
	if request.Definition.Template == "" {
		return payload, nil
	}
	template, err := skinrun.TemplateOf(request.Definition.Template)
	if err != nil {
		// The backend's strict decoder owns the diagnostic.
		return payload, nil
	}
	if template.CodeOnly {
		return payload, nil
	}
	probes := make(map[string]runArtProbe, len(skinrun.Roles))
	for _, role := range skinrun.Roles {
		ref, _ := request.Definition.Art.RefOf(role)
		var content []byte
		var err error
		switch {
		case ref.Media != "":
			content, err = handler.runMediaFile(ref.Media)
		case ref.Path != "":
			content, err = handler.runResFile(ref.Path)
		default:
			continue
		}
		probe := runArtProbe{}
		if err == nil {
			sum := sha256.Sum256(content)
			probe.SHA256 = hex.EncodeToString(sum[:])
			if config, decodeErr := png.DecodeConfig(bytes.NewReader(content)); decodeErr == nil {
				probe.Width, probe.Height, probe.Decoded = config.Width, config.Height, true
			}
		}
		probes[role] = probe
	}
	document := map[string]any{"definition": request.Definition, "art_probe": probes}
	return json.Marshal(document)
}

// serveRunRes answers one composer read from the res tree allow-list.
func (handler Handler) serveRunRes(writer http.ResponseWriter, request *http.Request) {
	relative := strings.TrimPrefix(request.URL.Path, runResPrefix)
	if !runArtPathAllowed(relative) {
		writeRefusal(writer, http.StatusBadRequest, operatoragent.CodeBodyInvalid, "the res path is not on the run art allow-list")
		return
	}
	content, err := handler.runResFile(relative)
	if err != nil {
		writeRefusal(writer, http.StatusNotFound, operatoragent.CodeNotFound, "no such picture, plist or font")
		return
	}
	contentType := "application/octet-stream"
	switch strings.ToLower(path.Ext(relative)) {
	case ".png":
		contentType = "image/png"
	case ".plist":
		contentType = "application/xml"
	case ".ttf":
		contentType = "font/ttf"
	}
	setGUIHeaders(writer, contentType)
	writer.Header().Set("Cache-Control", "no-store")
	writer.WriteHeader(http.StatusOK)
	_, _ = writer.Write(content)
}
