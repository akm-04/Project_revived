package runbuilder

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image/png"
	"path"

	"gxb.local/backend/v2/internal/domain/events/skinrun"
)

// Overlay is one staged run's materialised files. Code keys are client paths
// for the otabuild client tree (src/ and patches/); Assets keys are res/ paths
// for the assets lane.
type Overlay struct {
	Code   map[string][]byte
	Assets map[string][]byte
}

// OverlayInput carries the run plus the exact bytes the definition pinned.
type OverlayInput struct {
	Template     skinrun.Template
	Definition   skinrun.Definition
	Compiled     skinrun.Compiled
	CurrentPNG   []byte
	CurrentPlist []byte
	Art          map[string][]byte
}

type patchDocument struct {
	Target        string            `json:"target"`
	StockSHA256   string            `json:"stock_sha256"`
	Kind          string            `json:"kind"`
	Anchor        string            `json:"anchor"`
	Insert        string            `json:"insert"`
	Substitutions map[string]string `json:"substitutions"`
	Origin        string            `json:"origin"`
}

// Materialize writes the code-lane overlay (the whole client table and the six
// stock-row patches) and the assets-lane overlay (the rewritten atlas and the
// run pictures). It refuses art whose bytes are not the pinned sha256.
func Materialize(input OverlayInput) (Overlay, error) {
	if input.Template.ID == "" || input.Definition.Template != input.Template.ID {
		return Overlay{}, fmt.Errorf("%w: the definition does not match the template", ErrUnavailable)
	}
	if input.Template.CodeOnly {
		if err := skinrun.CheckMarketCatalogue(input.Definition, input.Compiled.MarketCatalogue); err != nil {
			return Overlay{}, err
		}
		if len(input.Compiled.ClientTable) == 0 {
			return Overlay{}, fmt.Errorf("%w: the compiled client table is empty", ErrUnavailable)
		}
		return Overlay{
			Code:   map[string][]byte{path.Join("src", input.Template.ClientTablePath): input.Compiled.ClientTable},
			Assets: map[string][]byte{},
		}, nil
	}
	if err := verifyArt(input.Definition, input.Template, input.Art); err != nil {
		return Overlay{}, err
	}
	if err := skinrun.CheckCatalogue(input.Definition, input.Compiled.Catalogue); err != nil {
		return Overlay{}, err
	}
	if len(input.Compiled.ClientTable) == 0 {
		return Overlay{}, fmt.Errorf("%w: the compiled client table is empty", ErrUnavailable)
	}
	atlas, err := PackAtlas(AtlasInput{Template: input.Template, CurrentPNG: input.CurrentPNG, CurrentPlist: input.CurrentPlist, Left: input.Art[skinrun.RoleLeft], Right: input.Art[skinrun.RoleRight]})
	if err != nil {
		return Overlay{}, err
	}
	overlay := Overlay{Code: map[string][]byte{}, Assets: map[string][]byte{}}
	overlay.Code[path.Join("src", input.Template.ClientTablePath)] = input.Compiled.ClientTable
	for _, patch := range input.Compiled.Patches {
		document := patchDocument{
			Target: patch.Target, StockSHA256: patch.StockSHA256, Kind: patch.Kind, Anchor: patch.Anchor,
			Insert: patch.OverlayMember(), Substitutions: map[string]string{}, Origin: "skinrun",
		}
		encoded, err := json.MarshalIndent(document, "", "  ")
		if err != nil {
			return Overlay{}, err
		}
		overlay.Code[path.Join("patches", patch.Name, "patch.json")] = append(encoded, byte(10))
		overlay.Code[path.Join("patches", patch.Name, patch.OverlayMember())] = patch.Insert
	}
	pageDir := path.Dir(input.Template.DefaultBackgroundPath)
	overlay.Assets[path.Join("web", pageDir, "1149.png")] = atlas.PNG
	overlay.Assets[path.Join("web", pageDir, "1149.plist")] = atlas.Plist
	backgroundPath := input.Definition.Art.Background.Path
	if backgroundPath == "" {
		backgroundPath = path.Join(pageDir, "1149_bg.png")
	}
	overlay.Assets[path.Join("web", backgroundPath)] = input.Art[skinrun.RoleBackground]
	activity := fmt.Sprint(input.Template.ActivityID)
	overlay.Assets[path.Join("web", "images", "activities", activity+".png")] = input.Art[skinrun.RoleTab]
	overlay.Assets[path.Join("web", "images", "activities", activity+"_0.png")] = input.Art[skinrun.RoleSelectedTab]
	return overlay, nil
}

func verifyArt(definition skinrun.Definition, template skinrun.Template, art map[string][]byte) error {
	for _, role := range skinrun.Roles {
		ref, _ := definition.Art.RefOf(role)
		content, found := art[role]
		if !found || len(content) == 0 {
			return fmt.Errorf("%w: art %s has no bytes", skinrun.ErrArt, role)
		}
		sum := sha256.Sum256(content)
		if hex.EncodeToString(sum[:]) != ref.SHA256 {
			return fmt.Errorf("%w: art %s changed since it was staged", skinrun.ErrArt, role)
		}
		width, height, err := pngSize(content)
		if err != nil {
			return fmt.Errorf("%w: art %s: %v", skinrun.ErrArt, role, err)
		}
		if width != ref.Width || height != ref.Height {
			return fmt.Errorf("%w: art %s is %dx%d, the run pinned %dx%d", skinrun.ErrArt, role, width, height, ref.Width, ref.Height)
		}
	}
	return nil
}

func pngSize(content []byte) (int, int, error) {
	config, err := png.DecodeConfig(bytes.NewReader(content))
	if err != nil {
		return 0, 0, err
	}
	return config.Width, config.Height, nil
}
