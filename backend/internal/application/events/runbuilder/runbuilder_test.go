package runbuilder

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/application/operatorcatalog"
	"gxb.local/backend/v2/internal/domain/events/academymarket"
	"gxb.local/backend/v2/internal/domain/events/skinrun"
	"gxb.local/backend/v2/internal/foundation/tx"
)

func artwork(width, height int, base uint8) []byte {
	canvas := image.NewNRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			canvas.SetNRGBA(x, y, color.NRGBA{R: uint8(x % 251), G: uint8(y % 241), B: base, A: 255})
		}
	}
	var buffer bytes.Buffer
	if err := png.Encode(&buffer, canvas); err != nil {
		panic(err)
	}
	return buffer.Bytes()
}

func probeOf(role string, width, height int, content []byte) skinrun.ArtProbe {
	sum := sha256.Sum256(content)
	return skinrun.ArtProbe{Role: role, SHA256: hex.EncodeToString(sum[:]), Width: width, Height: height, Decoded: true}
}

func loadDefinition(t *testing.T) skinrun.Definition {
	t.Helper()
	raw, err := os.ReadFile("../../../../internal/domain/events/skinrun/testdata/snow_elf_run.json")
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	definition, err := skinrun.ParseDefinition(raw)
	if err != nil {
		t.Fatalf("parse fixture: %v", err)
	}
	return definition
}

func catalogueDocument() operatorcatalog.Document {
	entry := func(itemID int64, name string, subType int64) operatorcatalog.Entry {
		item := itemID
		sub := subType
		return operatorcatalog.Entry{ID: "item:" + name, ItemID: &item, Name: name, SubType: &sub}
	}
	return operatorcatalog.Document{ContentRevision: "rev", Entries: []operatorcatalog.Entry{
		entry(50001950, "Snow Elf", 8),
		entry(50001529, "Manjusaka", 8),
		entry(50009443, "TOP Atk Pack A", 0),
		entry(50009445, "TOP Def Pack A", 0),
	}}
}

func runArt() (map[string][]byte, map[string]skinrun.ArtProbe) {
	art := map[string][]byte{
		skinrun.RoleBackground:  artwork(1280, 720, 10),
		skinrun.RoleLeft:        artwork(832, 661, 20),
		skinrun.RoleRight:       artwork(832, 661, 30),
		skinrun.RoleTab:         artwork(199, 104, 40),
		skinrun.RoleSelectedTab: artwork(229, 125, 50),
	}
	probes := map[string]skinrun.ArtProbe{}
	for role, content := range art {
		bounds := map[string][2]int{
			skinrun.RoleBackground: {1280, 720}, skinrun.RoleLeft: {832, 661}, skinrun.RoleRight: {832, 661},
			skinrun.RoleTab: {199, 104}, skinrun.RoleSelectedTab: {229, 125},
		}[role]
		probes[role] = probeOf(role, bounds[0], bounds[1], content)
	}
	return art, probes
}

func TestValidateAndReadBackWithoutStore(t *testing.T) {
	definition := loadDefinition(t)
	art, probes := runArt()
	environment := EnvironmentFromCatalogue(catalogueDocument(), ItemIDs(definition), probes)
	view, err := Service{}.Validate(definition, environment)
	if err != nil {
		t.Fatalf("validate: %v", err)
	}
	if view.Name != "Snow Elf" || len(view.Catalogue.Rows) != 3 || view.ClientTableSHA256 == "" {
		t.Fatalf("view = %+v", view)
	}
	if view.Definition.Art.Left.SHA256 != probes[skinrun.RoleLeft].SHA256 {
		t.Fatal("the validated definition does not carry the probed art sha")
	}
	if b, ok := art[skinrun.RoleLeft]; !ok || len(b) == 0 {
		t.Fatal("missing art")
	}
}

func stockAtlas(t *testing.T) (skinrun.Template, []byte, []byte) {
	t.Helper()
	template, err := skinrun.TemplateOf(skinrun.TemplateSkinConsumePair)
	if err != nil {
		t.Fatalf("template: %v", err)
	}
	canvas := image.NewNRGBA(image.Rect(0, 0, template.AtlasSize.Width, template.AtlasSize.Height))
	for index, frame := range template.AtlasFrames {
		for y := frame.Rect.Y; y < frame.Rect.Y+frame.Rect.Height; y++ {
			for x := frame.Rect.X; x < frame.Rect.X+frame.Rect.Width; x++ {
				canvas.SetNRGBA(x, y, color.NRGBA{R: uint8(index), G: uint8(x % 251), B: uint8(y % 241), A: 255})
			}
		}
	}
	var buffer bytes.Buffer
	if err := png.Encode(&buffer, canvas); err != nil {
		t.Fatalf("encode: %v", err)
	}
	plan := skinrun.AtlasPlan{Width: template.AtlasSize.Width, Height: template.AtlasSize.Height, TextureName: "1149.png", Frames: template.AtlasFrames}
	return template, buffer.Bytes(), skinrun.RenderPlist(plan)
}

func sameColor(left, right color.Color) bool {
	leftR, leftG, leftB, leftA := left.RGBA()
	rightR, rightG, rightB, rightA := right.RGBA()
	return leftR == rightR && leftG == rightG && leftB == rightB && leftA == rightA
}

func TestPackAtlasCopiesFramesAndDrawsPersons(t *testing.T) {
	template, currentPNG, currentPlist := stockAtlas(t)
	left := artwork(832, 661, 60)
	right := artwork(832, 661, 70)
	output, err := PackAtlas(AtlasInput{Template: template, CurrentPNG: currentPNG, CurrentPlist: currentPlist, Left: left, Right: right})
	if err != nil {
		t.Fatalf("pack: %v", err)
	}
	if output.Plan.Width < 832*2 || output.Plan.Height != template.AtlasSize.Height+661+2 {
		t.Fatalf("plan = %dx%d", output.Plan.Width, output.Plan.Height)
	}
	packed, err := png.Decode(bytes.NewReader(output.PNG))
	if err != nil {
		t.Fatalf("decode output: %v", err)
	}
	current, err := png.Decode(bytes.NewReader(currentPNG))
	if err != nil {
		t.Fatalf("decode current: %v", err)
	}
	for _, frame := range template.AtlasFrames {
		if frame.Name == skinrun.LeftFrameName || frame.Name == skinrun.RightFrameName {
			continue
		}
		for y := frame.Rect.Y; y < frame.Rect.Y+frame.Rect.Height; y++ {
			for x := frame.Rect.X; x < frame.Rect.X+frame.Rect.Width; x++ {
				if !sameColor(packed.At(x, y), current.At(x, y)) {
					t.Fatalf("UI frame %s pixel %d,%d changed", frame.Name, x, y)
				}
			}
		}
	}
	leftDecoded, err := png.Decode(bytes.NewReader(left))
	if err != nil {
		t.Fatalf("decode left: %v", err)
	}
	leftRect, _ := output.Plan.PersonRect(skinrun.LeftFrameName)
	if !sameColor(packed.At(leftRect.X, leftRect.Y), leftDecoded.At(0, 0)) {
		t.Fatal("the left picture was not drawn at its rectangle")
	}
	rightRect, _ := output.Plan.PersonRect(skinrun.RightFrameName)
	rightDecoded, err := png.Decode(bytes.NewReader(right))
	if err != nil {
		t.Fatalf("decode right: %v", err)
	}
	if !sameColor(packed.At(rightRect.X, rightRect.Y), rightDecoded.At(0, 0)) {
		t.Fatal("the right picture was not drawn at its rectangle")
	}
	parsed, err := skinrun.ParsePlist(output.Plist)
	if err != nil {
		t.Fatalf("parse plist: %v", err)
	}
	if parsed.Width != output.Plan.Width || parsed.Height != output.Plan.Height {
		t.Fatalf("plist size = %dx%d", parsed.Width, parsed.Height)
	}
}

func TestMaterializeWritesBothOverlays(t *testing.T) {
	template, currentPNG, currentPlist := stockAtlas(t)
	definition := loadDefinition(t)
	art, probes := runArt()
	environment := EnvironmentFromCatalogue(catalogueDocument(), ItemIDs(definition), probes)
	view, err := Service{}.Validate(definition, environment)
	if err != nil {
		t.Fatalf("validate: %v", err)
	}
	compiled, err := skinrun.Compile(view.Definition, environment)
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	overlay, err := Materialize(OverlayInput{
		Template: template, Definition: view.Definition, Compiled: compiled,
		CurrentPNG: currentPNG, CurrentPlist: currentPlist, Art: art,
	})
	if err != nil {
		t.Fatalf("materialize: %v", err)
	}
	if len(overlay.Code) != 1+2*len(compiled.Patches) {
		t.Fatalf("code files = %d", len(overlay.Code))
	}
	if len(overlay.Assets) != 5 {
		t.Fatalf("asset files = %d", len(overlay.Assets))
	}
	if !bytes.Equal(overlay.Code["src/data/tables/activity_skin_consume_set.lua"], compiled.ClientTable) {
		t.Fatal("the code overlay does not carry the compiled table")
	}
	var patch patchDocument
	if err := json.Unmarshal(overlay.Code["patches/skinrun_gift_99990011/patch.json"], &patch); err != nil {
		t.Fatalf("patch.json: %v", err)
	}
	if patch.Kind != "replace_exact" || patch.Target != "data/tables/gift.lua" || patch.Insert != "overlay.lua" {
		t.Fatalf("patch = %+v", patch)
	}
	if _, found := overlay.Assets["web/images/activities/1149_0.png"]; !found {
		t.Fatal("the selected tab was not written")
	}
}

type fakeRunTx struct{}

func (fakeRunTx) QueryRow(context.Context, string, ...any) tx.Row             { return nil }
func (fakeRunTx) Exec(context.Context, string, ...any) (tx.CommandTag, error) { return nil, nil }
func (fakeRunTx) Commit(context.Context) error                                { return nil }
func (fakeRunTx) Rollback(context.Context) error                              { return nil }

type fakeRunStore struct {
	runs map[int64]skinrun.Stored
	next int64
}

func (store *fakeRunStore) InsertSkinRunTx(_ context.Context, _ tx.Tx, stored skinrun.Stored) (int64, error) {
	store.next++
	stored.RunID = store.next
	if store.runs == nil {
		store.runs = map[int64]skinrun.Stored{}
	}
	store.runs[stored.RunID] = stored
	return stored.RunID, nil
}

func (store *fakeRunStore) SkinRunTx(_ context.Context, _ tx.Queryer, runID int64) (*skinrun.Stored, error) {
	stored, found := store.runs[runID]
	if !found {
		return nil, nil
	}
	return &stored, nil
}

func (store *fakeRunStore) ListSkinRunsTx(_ context.Context, _ tx.Queryer, limit int, afterRunID int64) ([]skinrun.Stored, error) {
	out := make([]skinrun.Stored, 0, len(store.runs))
	for runID := store.next; runID > 0 && len(out) < limit; runID-- {
		if afterRunID > 0 && runID >= afterRunID {
			continue
		}
		if stored, found := store.runs[runID]; found {
			out = append(out, stored)
		}
	}
	return out, nil
}

func academyDefinitionFromShipped() skinrun.Definition {
	items := academymarket.Items()
	rows := make([]skinrun.MarketRow, 0, len(items))
	for _, item := range items {
		rows = append(rows, skinrun.MarketRow{
			ID: item.ID, ItemID: item.ItemID, Name: item.Name, Num: item.Num, Price: item.Price,
			PersonalLimit: item.PersonalLimit, AllserverLimit: item.AllserverLimit, Hero: item.Hero,
		})
	}
	return skinrun.Definition{Template: skinrun.TemplateAcademyMarket, ActivityID: skinrun.ActivityAcademyMarket, Name: skinrun.DefaultAcademyMarketName, MarketRows: rows}
}

func academyCatalogueDocument() operatorcatalog.Document {
	items := academymarket.Items()
	entries := make([]operatorcatalog.Entry, 0, len(items))
	for _, item := range items {
		itemID := item.ItemID
		itemType := int64(0)
		if item.Hero {
			itemType = -1
		}
		entries = append(entries, operatorcatalog.Entry{ID: "item:" + item.Name, ItemID: &itemID, ItemType: &itemType, Name: item.Name})
	}
	return operatorcatalog.Document{ContentRevision: "rev", Entries: entries}
}

func TestAcademyMarketValidateStageShowListAndMaterialize(t *testing.T) {
	definition := academyDefinitionFromShipped()
	environment := EnvironmentFromCatalogue(academyCatalogueDocument(), ItemIDs(definition), nil)
	if len(environment.Items) != len(academymarket.Items()) {
		t.Fatalf("environment items = %d", len(environment.Items))
	}
	store := &fakeRunStore{}
	service := Service{Store: store}
	view, err := service.Validate(definition, environment)
	if err != nil {
		t.Fatalf("validate: %v", err)
	}
	if view.Template != skinrun.TemplateAcademyMarket || view.ActivityID != skinrun.ActivityAcademyMarket {
		t.Fatalf("view = %+v", view)
	}
	if len(view.MarketCatalogue) != len(academymarket.Items()) || len(view.Catalogue.Rows) != 0 {
		t.Fatalf("market catalogue = %d, skin catalogue rows = %d", len(view.MarketCatalogue), len(view.Catalogue.Rows))
	}
	staged, err := service.Stage(context.Background(), fakeRunTx{}, definition, environment, "root", time.Unix(1_700_000_000, 0))
	if err != nil {
		t.Fatalf("stage: %v", err)
	}
	if staged.RunID == 0 || staged.SHA256 == "" {
		t.Fatalf("staged = %+v", staged)
	}
	shown, err := service.Show(context.Background(), fakeRunTx{}, staged.RunID)
	if err != nil {
		t.Fatalf("show: %v", err)
	}
	if shown.RunID != staged.RunID || len(shown.MarketCatalogue) != len(academymarket.Items()) {
		t.Fatalf("shown = %+v", shown)
	}
	page, err := service.List(context.Background(), fakeRunTx{}, 20, 0)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(page.Runs) != 1 || page.Runs[0].RunID != staged.RunID {
		t.Fatalf("page = %+v", page)
	}
	template, err := skinrun.TemplateOf(skinrun.TemplateAcademyMarket)
	if err != nil {
		t.Fatal(err)
	}
	compiled, err := skinrun.Compile(staged.Definition, environment)
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	overlay, err := Materialize(OverlayInput{Template: template, Definition: staged.Definition, Compiled: compiled})
	if err != nil {
		t.Fatalf("materialize: %v", err)
	}
	if len(overlay.Assets) != 0 {
		t.Fatalf("assets = %d", len(overlay.Assets))
	}
	if len(overlay.Code) != 1 {
		t.Fatalf("code files = %d", len(overlay.Code))
	}
	if !bytes.Equal(overlay.Code["src/data/tables/activity_market_item.lua"], compiled.ClientTable) {
		t.Fatal("the code overlay does not carry the compiled market table")
	}
}

func TestMaterializeAcademyMarketRefusesAStaleCatalogue(t *testing.T) {
	definition := academyDefinitionFromShipped()
	environment := EnvironmentFromCatalogue(academyCatalogueDocument(), ItemIDs(definition), nil)
	compiled, err := skinrun.Compile(definition, environment)
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	compiled.MarketCatalogue = compiled.MarketCatalogue[:len(compiled.MarketCatalogue)-1]
	template, _ := skinrun.TemplateOf(skinrun.TemplateAcademyMarket)
	if _, err := Materialize(OverlayInput{Template: template, Definition: definition, Compiled: compiled}); err == nil {
		t.Fatal("materialize accepted a stale catalogue")
	}
}

func TestMaterializeRefusesChangedArt(t *testing.T) {
	template, currentPNG, currentPlist := stockAtlas(t)
	definition := loadDefinition(t)
	art, probes := runArt()
	environment := EnvironmentFromCatalogue(catalogueDocument(), ItemIDs(definition), probes)
	view, err := Service{}.Validate(definition, environment)
	if err != nil {
		t.Fatalf("validate: %v", err)
	}
	compiled, err := skinrun.Compile(view.Definition, environment)
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	art[skinrun.RoleLeft] = artwork(832, 661, 99)
	_, err = Materialize(OverlayInput{Template: template, Definition: view.Definition, Compiled: compiled, CurrentPNG: currentPNG, CurrentPlist: currentPlist, Art: art})
	if err == nil {
		t.Fatal("materialize accepted changed art")
	}
}
