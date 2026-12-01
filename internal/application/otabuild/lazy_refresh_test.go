package otabuild

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	apprelease "gxb.local/backend/v2/internal/application/otarelease"
	domain "gxb.local/backend/v2/internal/domain/otarelease"
)

type lazyRefreshCase struct {
	fixture       *fixture
	input         Input
	recoveredPath string
}

func newLazyRefreshCase(t *testing.T, rows []catalogRow, delivered []resSidecarEntry) lazyRefreshCase {
	t.Helper()
	fixture := newFixture(t)
	fixture.addSource(t, "app/example/Feature.lua", []byte("return {}\n"))
	fixture.addCatalog(t, rows)
	sidecarPath := filepath.Join(t.TempDir(), "active.zip.res.json")
	encoded, err := json.Marshal(resSidecarDocument{Entries: delivered})
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, sidecarPath, encoded)
	recoveredPath := t.TempDir()
	input := fixture.input("1.631.2")
	input.LazyRefresh = true
	input.AssetsSidecar = sidecarPath
	input.RecoveredResPath = recoveredPath
	return lazyRefreshCase{fixture: fixture, input: input, recoveredPath: recoveredPath}
}

func readLazyMap(t *testing.T, updatesDirectory string, request domain.BuildRequest) map[string]string {
	t.Helper()
	assembled := readAssembled(t, updatesDirectory, request)
	var lazyMap map[string]string
	if err := json.Unmarshal(zipEntry(t, assembled, lazyFileMember), &lazyMap); err != nil {
		t.Fatal(err)
	}
	return lazyMap
}

func sortedKeys(lazyMap map[string]string) []string {
	keys := make([]string, 0, len(lazyMap))
	for key := range lazyMap {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func readCodeSidecar(t *testing.T, updatesDirectory string, request domain.BuildRequest) map[string]resSidecarEntry {
	t.Helper()
	name := request.Version + "-" + request.SHA256[:12] + ".zip.res.json"
	content, err := os.ReadFile(filepath.Join(updatesDirectory, name))
	if err != nil {
		t.Fatalf("code res sidecar: %v", err)
	}
	var document resSidecarDocument
	if err := json.Unmarshal(content, &document); err != nil {
		t.Fatal(err)
	}
	rows := map[string]resSidecarEntry{}
	for _, row := range document.Entries {
		rows[row.Path] = row
	}
	return rows
}

// TestLazyRefreshKeepsOnlyUndeliveredCatalogueRows is OA-8 items 1-3: the code
// lazyFile.json carries a marker for every force=0 catalogue row the ACTIVE
// assets release did not deliver; a delivered row and a force=1 row never get
// one; a recovered undelivered row carries the recovered md5 and size and a code
// sidecar row; an unrecovered row keeps its marker but gets no sidecar row.
func TestLazyRefreshKeepsOnlyUndeliveredCatalogueRows(t *testing.T) {
	deliveredContent := []byte("delivered")
	recoveredContent := []byte("recovered bytes with another md5")
	missingMD5 := strings.Repeat("b", 32)
	rows := []catalogRow{
		assetRow("res/web/images/delivered.png", md5Hex(deliveredContent), int64(len(deliveredContent))),
		assetRow("res/web/images/recovered.png", strings.Repeat("c", 32), 4),
		assetRow("res/web/images/missing.png", missingMD5, 7),
		{Path: "res/web/images/forced.png", MD5: strings.Repeat("d", 32), Size: 9, Force: 1},
	}
	delivered := []resSidecarEntry{
		{Path: "web/images/delivered.png", MD5: md5Hex(deliveredContent), Size: int64(len(deliveredContent))},
	}
	testCase := newLazyRefreshCase(t, rows, delivered)
	assetResFile(t, testCase.recoveredPath, "web/images/delivered.png", deliveredContent)
	assetResFile(t, testCase.recoveredPath, "web/images/recovered.png", recoveredContent)

	result := testCase.fixture.buildResult(t, testCase.input)
	lazyMap := readLazyMap(t, testCase.fixture.updates, result.Request)
	wantKeys := []string{
		"__lazy__res___web___images___missing.png",
		"__lazy__res___web___images___recovered.png",
	}
	if got := sortedKeys(lazyMap); strings.Join(got, ",") != strings.Join(wantKeys, ",") {
		t.Fatalf("lazy keys = %v, want %v", got, wantKeys)
	}
	if _, marked := lazyMap["__lazy__res___web___images___delivered.png"]; marked {
		t.Fatal("a delivered row kept a lazy marker")
	}
	if _, marked := lazyMap["__lazy__res___web___images___forced.png"]; marked {
		t.Fatal("a force=1 row got a lazy marker")
	}
	recoveredValue := lazyValueOf(t, lazyMap, "__lazy__res___web___images___recovered.png")
	if recoveredValue.Path != "res/web/images/recovered.png" || recoveredValue.MD5 != md5Hex(recoveredContent) || recoveredValue.Size != int64(len(recoveredContent)) {
		t.Fatalf("recovered lazy value = %+v", recoveredValue)
	}
	missingValue := lazyValueOf(t, lazyMap, "__lazy__res___web___images___missing.png")
	if missingValue.MD5 != missingMD5 || missingValue.Size != 7 {
		t.Fatalf("missing lazy value = %+v", missingValue)
	}

	sidecar := readCodeSidecar(t, testCase.fixture.updates, result.Request)
	if len(sidecar) != 1 {
		t.Fatalf("code sidecar rows = %v", sidecar)
	}
	if sidecar["web/images/recovered.png"].MD5 != md5Hex(recoveredContent) || sidecar["web/images/recovered.png"].Size != int64(len(recoveredContent)) {
		t.Fatalf("recovered sidecar row = %+v", sidecar["web/images/recovered.png"])
	}
	if _, advertised := sidecar["web/images/missing.png"]; advertised {
		t.Fatal("an unrecovered row reached the code sidecar")
	}
	if _, shipped := sidecar["web/images/delivered.png"]; shipped {
		t.Fatal("a delivered row reached the code sidecar")
	}
	if result.Report.LazyConsidered != 3 || result.Report.LazySupplied != 1 || result.Report.LazyRetained != 2 || result.Report.LazyRecovered != 1 {
		t.Fatalf("report = %+v", result.Report)
	}
	if result.Report.SidecarDropped != 1 || len(result.Report.SidecarDroppedSample) != 1 || result.Report.SidecarDroppedSample[0] != "res/web/images/missing.png" {
		t.Fatalf("dropped sidecar report = %+v", result.Report)
	}
}

// TestLazyRefreshUnionsDeliveredAssetsRow is fix (a): a path the ACTIVE assets
// release delivered at another md5 than the stock catalogue is merged into the
// code release's version.json at the delivered md5 and size and keeps a lazy
// marker at that md5, so the client never falls back to the stock md5 no root
// has (1149_bg: stock ea6d88, delivered 1de4e5e). The code release emits no
// sidecar row for it because the assets release serves it, and reports no
// dropped row.
func TestLazyRefreshUnionsDeliveredAssetsRow(t *testing.T) {
	deliveredContent := []byte("snow elf background delivered by the assets lane")
	deliveredPath := "res/web/windows/activities/1149/1149_bg.png"
	relativePath := "web/windows/activities/1149/1149_bg.png"
	stockMD5 := strings.Repeat("e", 32)
	recoveredContent := []byte("recovered image")
	rows := []catalogRow{
		assetRow(deliveredPath, stockMD5, 195991),
		assetRow("res/web/images/recovered.png", strings.Repeat("c", 32), 4),
	}
	delivered := []resSidecarEntry{
		{Path: relativePath, MD5: md5Hex(deliveredContent), Size: int64(len(deliveredContent))},
	}
	testCase := newLazyRefreshCase(t, rows, delivered)
	assetResFile(t, testCase.recoveredPath, relativePath, deliveredContent)
	assetResFile(t, testCase.recoveredPath, "web/images/recovered.png", recoveredContent)
	testCase.input.ResPath = t.TempDir()
	assetResFile(t, testCase.input.ResPath, relativePath, deliveredContent)

	result := testCase.fixture.buildResult(t, testCase.input)
	merged, found := shippedCatalogRows(t, readAssembled(t, testCase.fixture.updates, result.Request))[deliveredPath]
	if !found {
		t.Fatalf("%s is missing from the shipped catalogue", deliveredPath)
	}
	if merged.Force != 0 || merged.MD5 != md5Hex(deliveredContent) || merged.Size != int64(len(deliveredContent)) {
		t.Fatalf("delivered row = %+v, want the assets md5 %s and size %d", merged, md5Hex(deliveredContent), len(deliveredContent))
	}
	if merged.MD5 == stockMD5 {
		t.Fatal("the shipped catalogue kept the stock md5")
	}

	lazyMap := readLazyMap(t, testCase.fixture.updates, result.Request)
	value := lazyValueOf(t, lazyMap, "__lazy__res___web___windows___activities___1149___1149_bg.png")
	if value.Path != deliveredPath || value.MD5 != md5Hex(deliveredContent) || value.Size != int64(len(deliveredContent)) {
		t.Fatalf("delivered marker = %+v, want the assets md5 and size", value)
	}

	sidecar := readCodeSidecar(t, testCase.fixture.updates, result.Request)
	if _, advertised := sidecar[relativePath]; advertised {
		t.Fatal("the code release shadowed the assets row")
	}
	if result.Report.SidecarDropped != 0 {
		t.Fatalf("dropped sidecar report = %+v", result.Report)
	}
	if result.Report.LazyConsidered != 2 || result.Report.LazySupplied != 0 || result.Report.LazyRetained != 2 || result.Report.LazyRecovered != 1 {
		t.Fatalf("report = %+v", result.Report)
	}
}

// TestLazyRefreshDropsUnservableSidecarRows is fix (b): the code release never
// advertises a file it cannot serve from recovered_res_path. An unrecovered
// catalogue row keeps its lazy marker (OA-8) but gets no sidecar row, so it
// cannot shadow an assets row (lucky_star_icon f9a56c); an assets row whose
// file is missing or has another md5 under res_path is not merged into the
// catalogue and is reported instead of advertised.
func TestLazyRefreshDropsUnservableSidecarRows(t *testing.T) {
	t.Run("unrecovered catalogue row", func(t *testing.T) {
		missingPath := "res/web/images/icon/lucky_star_icon.png"
		missingMD5 := strings.Repeat("f", 32)
		recoveredContent := []byte("recovered bytes")
		otherContent := []byte("other")
		rows := []catalogRow{
			assetRow(missingPath, missingMD5, 3638),
			assetRow("res/web/images/recovered.png", strings.Repeat("c", 32), 4),
		}
		delivered := []resSidecarEntry{
			{Path: "web/images/other.png", MD5: md5Hex(otherContent), Size: int64(len(otherContent))},
		}
		testCase := newLazyRefreshCase(t, rows, delivered)
		assetResFile(t, testCase.recoveredPath, "web/images/recovered.png", recoveredContent)
		testCase.input.ResPath = t.TempDir()
		assetResFile(t, testCase.input.ResPath, "web/images/other.png", otherContent)

		result := testCase.fixture.buildResult(t, testCase.input)
		sidecar := readCodeSidecar(t, testCase.fixture.updates, result.Request)
		if _, advertised := sidecar["web/images/icon/lucky_star_icon.png"]; advertised {
			t.Fatal("an unrecovered row reached the code sidecar")
		}
		if _, advertised := sidecar["web/images/recovered.png"]; !advertised {
			t.Fatal("the recovered row is missing from the code sidecar")
		}
		if len(sidecar) != 1 {
			t.Fatalf("code sidecar = %+v", sidecar)
		}
		value := lazyValueOf(t, readLazyMap(t, testCase.fixture.updates, result.Request), "__lazy__res___web___images___icon___lucky_star_icon.png")
		if value.MD5 != missingMD5 || value.Size != 3638 {
			t.Fatalf("unrecovered marker = %+v, want the stock md5", value)
		}
		if result.Report.SidecarDropped != 1 || len(result.Report.SidecarDroppedSample) != 1 || result.Report.SidecarDroppedSample[0] != missingPath {
			t.Fatalf("dropped sidecar report = %+v", result.Report)
		}
	})

	t.Run("assets row with another md5", func(t *testing.T) {
		deliveredPath := "res/web/images/delivered.png"
		stockMD5 := strings.Repeat("a", 32)
		sidecarMD5 := strings.Repeat("b", 32)
		rows := []catalogRow{assetRow(deliveredPath, stockMD5, 5)}
		delivered := []resSidecarEntry{
			{Path: "web/images/delivered.png", MD5: sidecarMD5, Size: 5},
		}
		testCase := newLazyRefreshCase(t, rows, delivered)
		testCase.input.ResPath = t.TempDir()
		assetResFile(t, testCase.input.ResPath, "web/images/delivered.png", []byte("different bytes"))

		result := testCase.fixture.buildResult(t, testCase.input)
		merged, found := shippedCatalogRows(t, readAssembled(t, testCase.fixture.updates, result.Request))[deliveredPath]
		if !found || merged.MD5 != stockMD5 || merged.Size != 5 {
			t.Fatalf("delivered row = %+v, want the stock row back", merged)
		}
		if _, advertised := readCodeSidecar(t, testCase.fixture.updates, result.Request)["web/images/delivered.png"]; advertised {
			t.Fatal("an unverified assets row reached the code sidecar")
		}
		value := lazyValueOf(t, readLazyMap(t, testCase.fixture.updates, result.Request), "__lazy__res___web___images___delivered.png")
		if value.MD5 != stockMD5 || value.Size != 5 {
			t.Fatalf("unverified assets marker = %+v, want the stock md5", value)
		}
		if result.Report.SidecarDropped != 1 || len(result.Report.SidecarDroppedSample) != 1 || result.Report.SidecarDroppedSample[0] != deliveredPath {
			t.Fatalf("dropped sidecar report = %+v", result.Report)
		}
	})
}

// TestCodeReleaseServesRecoveredUndeliveredMarker is OA-8 item 4: the code
// release's /res index serves the recovered undelivered file at the marker md5.
func TestCodeReleaseServesRecoveredUndeliveredMarker(t *testing.T) {
	recoveredContent := []byte("recovered bytes")
	rows := []catalogRow{assetRow("res/web/images/recovered.png", strings.Repeat("c", 32), 4)}
	delivered := []resSidecarEntry{{Path: "web/images/delivered.png", MD5: strings.Repeat("d", 32), Size: 5}}
	testCase := newLazyRefreshCase(t, rows, delivered)
	assetResFile(t, testCase.recoveredPath, "web/images/recovered.png", recoveredContent)

	result := testCase.fixture.buildResult(t, testCase.input)
	lazyValue := lazyValueOf(t, readLazyMap(t, testCase.fixture.updates, result.Request), "__lazy__res___web___images___recovered.png")
	if lazyValue.MD5 != md5Hex(recoveredContent) {
		t.Fatalf("marker md5 = %s, want %s", lazyValue.MD5, md5Hex(recoveredContent))
	}

	var volumes []domain.PackageVolume
	if err := json.Unmarshal(result.Request.PackageFiles, &volumes); err != nil {
		t.Fatal(err)
	}
	raw := domain.RawRelease{
		Version:      result.Request.Version,
		Lane:         result.Request.Lane,
		State:        string(domain.StateActive),
		PackageFiles: result.Request.PackageFiles,
		TotalSize:    result.Request.TotalSize,
		MD5:          result.Request.MD5,
		SHA256:       result.Request.SHA256,
		Manifest:     result.Request.Manifest,
	}
	settings := domain.DefaultSettings()
	settings.RecoveredResPath = testCase.recoveredPath
	serving := &apprelease.Serving{
		Load:     func(context.Context) ([]domain.RawRelease, error) { return []domain.RawRelease{raw}, nil },
		Root:     filepath.Dir(filepath.Dir(testCase.fixture.updates)),
		Settings: apprelease.NewSettingsValue(settings),
	}
	if err := serving.Refresh(context.Background()); err != nil {
		t.Fatalf("refresh: %v", err)
	}
	file, _, _, found, err := serving.OpenResource(context.Background(), "recovered.png."+lazyValue.MD5)
	if err != nil || !found {
		t.Fatalf("the code release did not serve the recovered row: %v", err)
	}
	defer file.Close()
	content, err := io.ReadAll(file)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(content, recoveredContent) {
		t.Fatalf("served content = %q", content)
	}
}

// TestCodeReleaseServesDirectlyShippedFileSidecar is OTA_SILENT_CSB_V1
// amendment A1.1: a directly shipped file also gets a /res sidecar row at its
// recovered relative path and md5, so the serving code opens it under
// recovered_res_path and a device that still holds a lazy marker downloads the
// shipped bytes instead of retrying a 404. The .csb covers the silent kind and
// the title png covers the A1.2 path prefix.
func TestCodeReleaseServesDirectlyShippedFileSidecar(t *testing.T) {
	csbPath := "res/web/windows/awake_hero_wnd/awake_hero.csb"
	csbContent := []byte("recovered stock csb bytes")
	titlePath := "res/web/windows/activities/title/1002_title.png"
	titleContent := []byte("activity title bytes")
	rows := []catalogRow{
		assetRow(csbPath, strings.Repeat("a", 32), 856),
		assetRow(titlePath, strings.Repeat("b", 32), 4),
		assetRow("res/web/images/missing.png", strings.Repeat("e", 32), 7),
	}
	delivered := []resSidecarEntry{{Path: "web/images/delivered.png", MD5: strings.Repeat("d", 32), Size: 1_000_000}}
	testCase := newLazyRefreshCase(t, rows, delivered)
	assetResFile(t, testCase.recoveredPath, "web/windows/awake_hero_wnd/awake_hero.csb", csbContent)
	assetResFile(t, testCase.recoveredPath, "web/windows/activities/title/1002_title.png", titleContent)

	result := testCase.fixture.buildResult(t, testCase.input)
	if result.Report.Shipped != 2 {
		t.Fatalf("shipped report = %+v", result.Report)
	}

	var volumes []domain.PackageVolume
	if err := json.Unmarshal(result.Request.PackageFiles, &volumes); err != nil {
		t.Fatal(err)
	}
	raw := domain.RawRelease{
		Version:      result.Request.Version,
		Lane:         result.Request.Lane,
		State:        string(domain.StateActive),
		PackageFiles: result.Request.PackageFiles,
		TotalSize:    result.Request.TotalSize,
		MD5:          result.Request.MD5,
		SHA256:       result.Request.SHA256,
		Manifest:     result.Request.Manifest,
	}
	settings := domain.DefaultSettings()
	settings.RecoveredResPath = testCase.recoveredPath
	serving := &apprelease.Serving{
		Load:     func(context.Context) ([]domain.RawRelease, error) { return []domain.RawRelease{raw}, nil },
		Root:     filepath.Dir(filepath.Dir(testCase.fixture.updates)),
		Settings: apprelease.NewSettingsValue(settings),
	}
	if err := serving.Refresh(context.Background()); err != nil {
		t.Fatalf("refresh: %v", err)
	}
	for _, want := range []struct {
		name string
		body []byte
	}{
		{"awake_hero.csb", csbContent},
		{"1002_title.png", titleContent},
	} {
		file, _, servedPath, found, err := serving.OpenResource(context.Background(), want.name+"."+md5Hex(want.body))
		if err != nil || !found {
			t.Fatalf("the code release did not serve %s: %v", want.name, err)
		}
		content, readErr := io.ReadAll(file)
		file.Close()
		if readErr != nil {
			t.Fatal(readErr)
		}
		if !bytes.Equal(content, want.body) {
			t.Fatalf("%s served %q from %s", want.name, content, servedPath)
		}
	}
}

// TestLazyRefreshRefusesUnusableDelivery is OA-8 item 3's fail-closed rule.
func TestLazyRefreshRefusesUnusableDelivery(t *testing.T) {
	requireLuaCompilers(t)
	delivered := []resSidecarEntry{{Path: "web/images/delivered.png", MD5: strings.Repeat("d", 32), Size: 5}}
	rows := []catalogRow{assetRow("res/web/images/delivered.png", strings.Repeat("d", 32), 5)}

	t.Run("missing catalogue", func(t *testing.T) {
		fixture := newFixture(t)
		fixture.addSource(t, "app/example/Feature.lua", []byte("return {}\n"))
		sidecarPath := filepath.Join(t.TempDir(), "active.zip.res.json")
		encoded, err := json.Marshal(resSidecarDocument{Entries: delivered})
		if err != nil {
			t.Fatal(err)
		}
		writeTestFile(t, sidecarPath, encoded)
		input := fixture.input("1.631.2")
		input.LazyRefresh = true
		input.AssetsSidecar = sidecarPath
		input.ResPath = t.TempDir()
		if _, err := Build(context.Background(), input); !errors.Is(err, ErrCatalogInvalid) {
			t.Fatalf("error = %v, want %v", err, ErrCatalogInvalid)
		}
	})

	t.Run("missing delivered sidecar", func(t *testing.T) {
		testCase := newLazyRefreshCase(t, rows, delivered)
		if err := os.Remove(testCase.input.AssetsSidecar); err != nil {
			t.Fatal(err)
		}
		if _, err := Build(context.Background(), testCase.input); !errors.Is(err, ErrNoExactAssets) {
			t.Fatalf("error = %v, want %v", err, ErrNoExactAssets)
		}
	})

	t.Run("empty delivered sidecar", func(t *testing.T) {
		testCase := newLazyRefreshCase(t, rows, nil)
		if _, err := Build(context.Background(), testCase.input); !errors.Is(err, ErrNoExactAssets) {
			t.Fatalf("error = %v, want %v", err, ErrNoExactAssets)
		}
	})

	t.Run("no undelivered row", func(t *testing.T) {
		testCase := newLazyRefreshCase(t, rows, delivered)
		if _, err := Build(context.Background(), testCase.input); !errors.Is(err, ErrCatalogInvalid) {
			t.Fatalf("error = %v, want %v", err, ErrCatalogInvalid)
		}
	})
}

// TestLazyRefreshRejectsCatalogueBackslashPath is A-220's full-Build
// regression: a backslash extra-catalogue row used to be normalized only after
// validation, so the ZIP committed a traversal lazy marker. The build must now
// refuse before any artifact is committed.
func TestLazyRefreshRejectsCatalogueBackslashPath(t *testing.T) {
	requireLuaCompilers(t)
	digest := strings.Repeat("a", 32)
	testCase := newLazyRefreshCase(t,
		[]catalogRow{assetRow("res/web/images/delivered.png", digest, 5)},
		[]resSidecarEntry{{Path: "web/images/delivered.png", MD5: digest, Size: 5}},
	)
	content := []byte("audit")
	name := `..\outside.ogg`
	if err := os.MkdirAll(filepath.Join(testCase.recoveredPath, "web"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(testCase.recoveredPath, "web", name), content, 0o600); err != nil {
		t.Fatal(err)
	}
	row := "path,md5,size\nres/web/" + name + "," + md5Hex(content) + ",5\n"
	if err := os.WriteFile(filepath.Join(testCase.recoveredPath, extraCatalogueFile), []byte(row), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Build(context.Background(), testCase.input); !errors.Is(err, ErrCatalogInvalid) {
		t.Fatalf("Build accepted a malformed extra catalogue: %v", err)
	}
	if entries, err := os.ReadDir(testCase.fixture.updates); err == nil && len(entries) > 0 {
		t.Fatalf("a refused build committed updates: %v", entries)
	}
}

// TestLazyRefreshResolvesRecoveredOnlyUnderRecoveredResPath is OA-9 item 1: a
// file present only under res_path is not recovered, so its marker keeps the
// catalogue md5, the report counts no recovered row and the code release emits
// no sidecar row for it.
func TestLazyRefreshResolvesRecoveredOnlyUnderRecoveredResPath(t *testing.T) {
	catalogMD5 := strings.Repeat("a", 32)
	rows := []catalogRow{assetRow("res/web/images/original.png", catalogMD5, 3)}
	delivered := []resSidecarEntry{{Path: "web/images/delivered.png", MD5: strings.Repeat("d", 32), Size: 5}}
	testCase := newLazyRefreshCase(t, rows, delivered)
	testCase.input.ResPath = t.TempDir()
	assetResFile(t, testCase.input.ResPath, "web/images/original.png", []byte("res_path bytes with another md5"))

	result := testCase.fixture.buildResult(t, testCase.input)
	if result.Report.LazyRecovered != 0 {
		t.Fatalf("a res_path file counted as recovered: %+v", result.Report)
	}
	lazyValue := lazyValueOf(t, readLazyMap(t, testCase.fixture.updates, result.Request), "__lazy__res___web___images___original.png")
	if lazyValue.MD5 != catalogMD5 || lazyValue.Size != 3 {
		t.Fatalf("lazy value = %+v, want the catalogue row", lazyValue)
	}
	sidecar := readCodeSidecar(t, testCase.fixture.updates, result.Request)
	if _, advertised := sidecar["web/images/original.png"]; advertised {
		t.Fatal("an unrecovered row reached the code sidecar")
	}
}

// TestLazyRefreshWithoutRecoveredResPathBuildsWithZeroRecovered is OA-9 item 3:
// an empty recovered_res_path still builds and reports recovered 0.
func TestLazyRefreshWithoutRecoveredResPathBuildsWithZeroRecovered(t *testing.T) {
	catalogMD5 := strings.Repeat("b", 32)
	rows := []catalogRow{assetRow("res/web/images/missing.png", catalogMD5, 7)}
	delivered := []resSidecarEntry{{Path: "web/images/delivered.png", MD5: strings.Repeat("d", 32), Size: 5}}
	testCase := newLazyRefreshCase(t, rows, delivered)
	testCase.input.RecoveredResPath = ""

	result := testCase.fixture.buildResult(t, testCase.input)
	if result.Report.LazyRecovered != 0 || result.Report.LazyRetained != 1 {
		t.Fatalf("report = %+v", result.Report)
	}
	lazyValue := lazyValueOf(t, readLazyMap(t, testCase.fixture.updates, result.Request), "__lazy__res___web___images___missing.png")
	if lazyValue.MD5 != catalogMD5 || lazyValue.Size != 7 {
		t.Fatalf("lazy value = %+v", lazyValue)
	}
}

// TestLazyRefreshRefusesMissingRecoveredResPath is OA-9 item 3: a set but
// unusable recovered_res_path is a typed refusal, not a silent empty recovery.
func TestLazyRefreshRefusesMissingRecoveredResPath(t *testing.T) {
	rows := []catalogRow{assetRow("res/web/images/missing.png", strings.Repeat("b", 32), 7)}
	delivered := []resSidecarEntry{{Path: "web/images/delivered.png", MD5: strings.Repeat("d", 32), Size: 5}}
	testCase := newLazyRefreshCase(t, rows, delivered)
	testCase.input.RecoveredResPath = filepath.Join(t.TempDir(), "missing")
	if _, err := Build(context.Background(), testCase.input); !errors.Is(err, ErrRecoveredResPathMissing) {
		t.Fatalf("error = %v, want %v", err, ErrRecoveredResPathMissing)
	}
}

// TestLazyRefreshReadsStockCatalog proves the agent's stock_catalog reaches the
// code-lane lazy refresh when the baseline carries no version.json.
func TestLazyRefreshReadsStockCatalog(t *testing.T) {
	missingMD5 := strings.Repeat("b", 32)
	rows := []catalogRow{assetRow("res/web/images/missing.png", missingMD5, 7)}
	delivered := []resSidecarEntry{{Path: "web/images/delivered.png", MD5: strings.Repeat("d", 32), Size: 5}}
	testCase := newLazyRefreshCase(t, nil, delivered)

	catalogDirectory := t.TempDir()
	encoded, err := json.Marshal(rows)
	if err != nil {
		t.Fatal(err)
	}
	for _, prefix := range []string{stockPrefix32, stockPrefix64} {
		writeTestFile(t, filepath.Join(catalogDirectory, filepath.FromSlash(prefix+"version.json")), encoded)
	}
	testCase.input.StockCatalog = catalogDirectory
	result := testCase.fixture.buildResult(t, testCase.input)
	lazyValue := lazyValueOf(t, readLazyMap(t, testCase.fixture.updates, result.Request), "__lazy__res___web___images___missing.png")
	if lazyValue.MD5 != missingMD5 || lazyValue.Size != 7 {
		t.Fatalf("lazy value = %+v", lazyValue)
	}
}

// TestLazyRefreshShipsRefreshedCatalogue is the silent-patch route for a
// recovered .csb whose bytes differ from the stock catalogue: the release
// carries the recovered md5 and size in both ABI copies and ships the file at
// its first search path as force=1 (design item 1), so the client applies it from
// the package instead of waiting for a lazy fetch CSLoader never makes.
func TestLazyRefreshShipsRefreshedCatalogue(t *testing.T) {
	recoveredContent := []byte("recovered bytes")
	recoveredPath := "res/web/windows/awake_hero_wnd/awake_hero.csb"
	untouchedMD5 := strings.Repeat("b", 32)
	rows := []catalogRow{
		assetRow(recoveredPath, strings.Repeat("a", 32), 856),
		assetRow("res/web/images/keep.png", untouchedMD5, 7),
		{Path: "src_64/app/example/Feature.lua", MD5: strings.Repeat("e", 32), Size: 12, Force: 1},
	}
	delivered := []resSidecarEntry{{Path: "web/images/delivered.png", MD5: strings.Repeat("d", 32), Size: 1_000_000}}
	testCase := newLazyRefreshCase(t, rows, delivered)
	assetResFile(t, testCase.recoveredPath, "web/windows/awake_hero_wnd/awake_hero.csb", recoveredContent)

	result := testCase.fixture.buildResult(t, testCase.input)
	assembled := readAssembled(t, testCase.fixture.updates, result.Request)

	seen := map[string][]catalogRow{}
	for _, prefix := range []string{"src_32/", "src_64/"} {
		var catalog []catalogRow
		if err := json.Unmarshal(zipEntry(t, assembled, prefix+catalogMember), &catalog); err != nil {
			t.Fatalf("%s%s: %v", prefix, catalogMember, err)
		}
		seen[prefix] = catalog
	}

	if !bytes.Equal(zipEntry(t, assembled, "src_32/"+catalogMember), zipEntry(t, assembled, "src_64/"+catalogMember)) {
		t.Fatal("the two ABI catalogues differ")
	}

	byPath := map[string]catalogRow{}
	for _, row := range seen["src_64/"] {
		byPath[row.Path] = row
	}
	recovered, found := byPath[recoveredPath]
	if !found {
		t.Fatalf("%s is missing from the shipped catalogue", recoveredPath)
	}
	if recovered.Force != 1 || recovered.MD5 != md5Hex(recoveredContent) || recovered.Size != int64(len(recoveredContent)) {
		t.Fatalf("recovered row = %s/%d force=%d, want %s/%d force=1", recovered.MD5, recovered.Size, recovered.Force, md5Hex(recoveredContent), len(recoveredContent))
	}
	untouched, found := byPath["res/web/images/keep.png"]
	if !found || untouched.MD5 != untouchedMD5 || untouched.Size != 7 {
		t.Fatalf("untouched row = %+v", untouched)
	}
	forced, found := byPath["src_64/app/example/Feature.lua"]
	if !found || forced.Force != 1 || forced.MD5 != strings.Repeat("e", 32) {
		t.Fatalf("force row = %+v", forced)
	}

	key, err := lazyKey(recoveredPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, marked := readLazyMap(t, testCase.fixture.updates, result.Request)[key]; marked {
		t.Fatal("a directly shipped csb kept a lazy marker")
	}
	if got := zipEntry(t, assembled, "res/web/windows/awake_hero_wnd/awake_hero.csb"); !bytes.Equal(got, recoveredContent) {
		t.Fatal("the recovered csb was not shipped at its first search path")
	}
	if result.Report.Shipped != 1 || result.Report.LazyRecovered != 0 {
		t.Fatalf("report = %+v", result.Report)
	}
}

// TestLazyRefreshShipsCsbsDirectly is design item 1: a recovered stock .csb and
// an undelivered extra .csb travel in the silent package as force=1 rows at
// their real md5 and size, with no lazy marker and a /res sidecar row at the
// shipped path (amendment A1.1); a recovered .png and an extra .ogg stay lazy.
func TestLazyRefreshShipsCsbsDirectly(t *testing.T) {
	deliveredContent := []byte("delivered")
	stockCsbPath := "res/web/windows/awake_hero_wnd/awake_hero.csb"
	stockCsb := []byte("recovered stock csb bytes")
	recoveredPngPath := "res/web/images/recovered.png"
	recoveredPng := []byte("recovered png bytes")
	extraCsbPath := "res/web/windows/activities/normal_activity.csb"
	extraCsb := []byte("extra csb bytes")
	extraOggPath := "res/web/sound/legacy2018/x/x_voice1.ogg"
	extraOgg := []byte("extra ogg bytes")
	rows := []catalogRow{
		assetRow("res/web/images/delivered.png", md5Hex(deliveredContent), int64(len(deliveredContent))),
		assetRow(stockCsbPath, strings.Repeat("a", 32), 856),
		assetRow(recoveredPngPath, strings.Repeat("c", 32), 4),
	}
	delivered := []resSidecarEntry{
		{Path: "web/images/delivered.png", MD5: md5Hex(deliveredContent), Size: 1_000_000},
	}
	testCase := newLazyRefreshCase(t, rows, delivered)
	assetResFile(t, testCase.recoveredPath, "web/windows/awake_hero_wnd/awake_hero.csb", stockCsb)
	assetResFile(t, testCase.recoveredPath, "web/images/recovered.png", recoveredPng)
	assetResFile(t, testCase.recoveredPath, "web/windows/activities/normal_activity.csb", extraCsb)
	assetResFile(t, testCase.recoveredPath, "web/sound/legacy2018/x/x_voice1.ogg", extraOgg)
	writeTestFile(t, filepath.Join(testCase.recoveredPath, extraCatalogueFile), []byte(
		"path,md5,size\n"+
			extraCsbPath+","+md5Hex(extraCsb)+","+strconv.Itoa(len(extraCsb))+"\n"+
			extraOggPath+","+md5Hex(extraOgg)+","+strconv.Itoa(len(extraOgg))+"\n"))

	result := testCase.fixture.buildResult(t, testCase.input)
	if result.Report.Shipped != 2 || result.Report.ShippedBytes != int64(len(stockCsb)+len(extraCsb)) || len(result.Report.ShippedSample) != 2 {
		t.Fatalf("shipped report = %+v", result.Report)
	}
	if result.Report.LazyRecovered != 1 {
		t.Fatalf("lazy recovered = %d, want 1 (the png)", result.Report.LazyRecovered)
	}

	assembled := readAssembled(t, testCase.fixture.updates, result.Request)
	if got := zipEntry(t, assembled, "res/web/windows/awake_hero_wnd/awake_hero.csb"); !bytes.Equal(got, stockCsb) {
		t.Fatal("the recovered stock csb was not shipped at its first search path")
	}
	if got := zipEntry(t, assembled, "res/web/windows/activities/normal_activity.csb"); !bytes.Equal(got, extraCsb) {
		t.Fatal("the extra csb was not shipped at its first search path")
	}

	var catalog []catalogRow
	if err := json.Unmarshal(zipEntry(t, assembled, "src_64/"+catalogMember), &catalog); err != nil {
		t.Fatal(err)
	}
	byPath := make(map[string]catalogRow, len(catalog))
	for _, row := range catalog {
		byPath[row.Path] = row
	}
	for _, want := range []struct {
		path string
		body []byte
	}{
		{stockCsbPath, stockCsb},
		{extraCsbPath, extraCsb},
	} {
		row, found := byPath[want.path]
		if !found || row.Force != 1 || row.MD5 != md5Hex(want.body) || row.Size != int64(len(want.body)) {
			t.Fatalf("shipped row %s = %+v, found %v", want.path, row, found)
		}
	}
	for _, want := range []struct {
		path string
		body []byte
	}{
		{recoveredPngPath, recoveredPng},
		{extraOggPath, extraOgg},
	} {
		row, found := byPath[want.path]
		if !found || row.Force != 0 || row.MD5 != md5Hex(want.body) || row.Size != int64(len(want.body)) {
			t.Fatalf("lazy row %s = %+v, found %v", want.path, row, found)
		}
	}

	lazyMap := readLazyMap(t, testCase.fixture.updates, result.Request)
	for _, path := range []string{stockCsbPath, extraCsbPath} {
		key, err := lazyKey(path)
		if err != nil {
			t.Fatal(err)
		}
		if _, marked := lazyMap[key]; marked {
			t.Fatalf("a shipped csb kept a lazy marker: %s", path)
		}
	}
	for _, want := range []struct {
		path string
		body []byte
	}{
		{recoveredPngPath, recoveredPng},
		{extraOggPath, extraOgg},
	} {
		key, err := lazyKey(want.path)
		if err != nil {
			t.Fatal(err)
		}
		value := lazyValueOf(t, lazyMap, key)
		if value.MD5 != md5Hex(want.body) || value.Size != int64(len(want.body)) {
			t.Fatalf("lazy marker %s = %+v", want.path, value)
		}
	}

	sidecar := readCodeSidecar(t, testCase.fixture.updates, result.Request)
	for _, want := range []struct {
		path string
		body []byte
	}{
		{"web/windows/awake_hero_wnd/awake_hero.csb", stockCsb},
		{"web/windows/activities/normal_activity.csb", extraCsb},
		{"web/images/recovered.png", recoveredPng},
		{"web/sound/legacy2018/x/x_voice1.ogg", extraOgg},
	} {
		row, found := sidecar[want.path]
		if !found || row.MD5 != md5Hex(want.body) || row.Size != int64(len(want.body)) {
			t.Fatalf("code sidecar row %s = %+v, found %v", want.path, row, found)
		}
	}
	if len(sidecar) != 4 {
		t.Fatalf("code sidecar rows = %v", sidecar)
	}
}

// TestSilentShippedEntriesUseFirstSearchPath is OTA_SILENT_CSB_V1 amendment A3:
// every file the silent package carries directly, whether a silent kind (.csb),
// a silent path prefix (the activity hero banner) or an
// OTA_SILENT_STOCK_REPLACE_V1 replacement, lands at res/web/<rest>, the client's
// first search path, while its version.json row and /res sidecar row keep the
// catalogue path and relative path they had before. A stale lazy copy lives at
// versionUpdatePath/res/web/<rest> (AssetDownload.lua:1113-1134), and the client
// unzips the package into versionUpdatePath (UpdateScene_64.lua:1090,1164), so
// the entry replaces those bytes instead of being shadowed by them.
func TestSilentShippedEntriesUseFirstSearchPath(t *testing.T) {
	csbPath := "res/web/windows/activities/1102/mizhu_treasure.csb"
	csbContent := []byte("recovered treasure csb bytes")
	heroPath := "res/web/windows/activities/hero/activities_99990011.png"
	heroContent := []byte("hero banner bytes")
	replacePath := "res/web/images/activities/1002.png"
	deliveredContent := []byte("delivered activity tile bytes")
	replaceContent := []byte("recovered activity tile with another md5")
	keepPath := "res/web/images/keep.png"
	keepMD5 := strings.Repeat("b", 32)
	rows := []catalogRow{
		assetRow(csbPath, strings.Repeat("a", 32), 856),
		assetRow(heroPath, strings.Repeat("c", 32), 4),
		assetRow(replacePath, md5Hex(deliveredContent), int64(len(deliveredContent))),
		assetRow(keepPath, keepMD5, 7),
	}
	delivered := []resSidecarEntry{
		{Path: "web/images/activities/1002.png", MD5: md5Hex(deliveredContent), Size: 1_000_000},
	}
	testCase := newLazyRefreshCase(t, rows, delivered)
	assetResFile(t, testCase.recoveredPath, "web/windows/activities/1102/mizhu_treasure.csb", csbContent)
	assetResFile(t, testCase.recoveredPath, "web/windows/activities/hero/activities_99990011.png", heroContent)
	assetResFile(t, testCase.recoveredPath, "web/images/activities/1002.png", replaceContent)

	result := testCase.fixture.buildResult(t, testCase.input)
	shippedBytes := int64(len(csbContent) + len(heroContent) + len(replaceContent))
	if result.Report.Shipped != 3 || result.Report.ShippedBytes != shippedBytes {
		t.Fatalf("shipped report = %+v", result.Report)
	}
	if result.Report.Replaced != 1 || len(result.Report.ReplacedSample) != 1 || result.Report.ReplacedSample[0] != replacePath {
		t.Fatalf("replaced report = %+v", result.Report)
	}
	if result.Report.LazyRecovered != 0 || result.Report.LazyRetained != 1 {
		t.Fatalf("lazy report = %+v", result.Report)
	}

	assembled := readAssembled(t, testCase.fixture.updates, result.Request)
	for _, want := range []struct {
		catalogPath string
		body        []byte
	}{
		{csbPath, csbContent},
		{heroPath, heroContent},
		{replacePath, replaceContent},
	} {
		if got := zipEntry(t, assembled, want.catalogPath); !bytes.Equal(got, want.body) {
			t.Fatalf("%s was not shipped at the first search path", want.catalogPath)
		}
	}
	for _, staleAlias := range []string{
		"res/windows/activities/1102/mizhu_treasure.csb",
		"res/windows/activities/hero/activities_99990011.png",
		"res/images/activities/1002.png",
	} {
		for _, file := range zipEntries(t, assembled) {
			if file.Name == staleAlias {
				t.Fatalf("%s still uses the bulk alias", staleAlias)
			}
		}
	}

	catalog := shippedCatalogRows(t, assembled)
	if len(catalog) != len(rows) {
		t.Fatalf("catalogue rows = %d, want %d: %v", len(catalog), len(rows), catalog)
	}
	for _, want := range []struct {
		catalogPath string
		body        []byte
	}{
		{csbPath, csbContent},
		{heroPath, heroContent},
		{replacePath, replaceContent},
	} {
		row, found := catalog[want.catalogPath]
		if !found || row.Force != 1 || row.MD5 != md5Hex(want.body) || row.Size != int64(len(want.body)) {
			t.Fatalf("shipped row %s = %+v, found %v", want.catalogPath, row, found)
		}
	}
	keepRow, found := catalog[keepPath]
	if !found || keepRow.Force != 0 || keepRow.MD5 != keepMD5 || keepRow.Size != 7 {
		t.Fatalf("lazy row %s = %+v, found %v", keepPath, keepRow, found)
	}

	sidecar := readCodeSidecar(t, testCase.fixture.updates, result.Request)
	if len(sidecar) != 3 {
		t.Fatalf("code sidecar rows = %d, want 3: %v", len(sidecar), sidecar)
	}
	for _, want := range []struct {
		relative string
		body     []byte
	}{
		{"web/windows/activities/1102/mizhu_treasure.csb", csbContent},
		{"web/windows/activities/hero/activities_99990011.png", heroContent},
		{"web/images/activities/1002.png", replaceContent},
	} {
		row, found := sidecar[want.relative]
		if !found || row.MD5 != md5Hex(want.body) || row.Size != int64(len(want.body)) {
			t.Fatalf("sidecar row %s = %+v, found %v", want.relative, row, found)
		}
	}
	if _, advertised := sidecar["web/images/keep.png"]; advertised {
		t.Fatal("an unrecovered row reached the code sidecar")
	}

	lazyMap := readLazyMap(t, testCase.fixture.updates, result.Request)
	for _, catalogPath := range []string{csbPath, heroPath, replacePath} {
		key, err := lazyKey(catalogPath)
		if err != nil {
			t.Fatal(err)
		}
		if _, marked := lazyMap[key]; marked {
			t.Fatalf("a directly shipped file kept a lazy marker: %s", catalogPath)
		}
	}
	keepKey, err := lazyKey(keepPath)
	if err != nil {
		t.Fatal(err)
	}
	keepValue := lazyValueOf(t, lazyMap, keepKey)
	if keepValue.MD5 != keepMD5 || keepValue.Size != 7 {
		t.Fatalf("unrecovered marker = %+v", keepValue)
	}
}

// TestLazyRefreshShipsActivityTitles is OTA_SILENT_CSB_V1 amendment A1.2: every
// catalogue path under res/web/windows/activities/title/ travels in the silent
// package as a force=1 row with a package entry and a /res sidecar row and no
// lazy marker, because the activity windows load their title with
// AssetLoader.loadSprite, which never calls AssetDownload; a recovered png
// outside that folder stays lazy.
func TestLazyRefreshShipsActivityTitles(t *testing.T) {
	titlePath := "res/web/windows/activities/title/1002_title.png"
	titleContent := []byte("activity title bytes")
	siblingPath := "res/web/windows/activities/1002.png"
	siblingContent := []byte("sibling activity png bytes")
	plainPath := "res/web/images/plain.png"
	plainContent := []byte("plain png bytes")
	rows := []catalogRow{
		assetRow(titlePath, strings.Repeat("a", 32), 4),
		assetRow(siblingPath, strings.Repeat("b", 32), 5),
		assetRow(plainPath, strings.Repeat("c", 32), 6),
	}
	delivered := []resSidecarEntry{{Path: "web/images/delivered.png", MD5: strings.Repeat("d", 32), Size: 1_000_000}}
	testCase := newLazyRefreshCase(t, rows, delivered)
	assetResFile(t, testCase.recoveredPath, "web/windows/activities/title/1002_title.png", titleContent)
	assetResFile(t, testCase.recoveredPath, "web/windows/activities/1002.png", siblingContent)
	assetResFile(t, testCase.recoveredPath, "web/images/plain.png", plainContent)

	result := testCase.fixture.buildResult(t, testCase.input)
	if result.Report.Shipped != 1 || result.Report.ShippedBytes != int64(len(titleContent)) || result.Report.LazyRecovered != 2 {
		t.Fatalf("report = %+v", result.Report)
	}

	assembled := readAssembled(t, testCase.fixture.updates, result.Request)
	if got := zipEntry(t, assembled, "res/web/windows/activities/title/1002_title.png"); !bytes.Equal(got, titleContent) {
		t.Fatal("the title png was not shipped at its first search path")
	}
	shippedRows := shippedCatalogRows(t, assembled)
	titleRow, found := shippedRows[titlePath]
	if !found || titleRow.Force != 1 || titleRow.MD5 != md5Hex(titleContent) || titleRow.Size != int64(len(titleContent)) {
		t.Fatalf("title row = %+v, found %v", titleRow, found)
	}

	lazyMap := readLazyMap(t, testCase.fixture.updates, result.Request)
	titleKey, err := lazyKey(titlePath)
	if err != nil {
		t.Fatal(err)
	}
	if _, marked := lazyMap[titleKey]; marked {
		t.Fatal("a directly shipped title kept a lazy marker")
	}

	sidecar := readCodeSidecar(t, testCase.fixture.updates, result.Request)
	titleSidecar, found := sidecar["web/windows/activities/title/1002_title.png"]
	if !found || titleSidecar.MD5 != md5Hex(titleContent) || titleSidecar.Size != int64(len(titleContent)) {
		t.Fatalf("title sidecar row = %+v, found %v", titleSidecar, found)
	}

	for _, want := range []struct {
		catalogPath string
		relative    string
		body        []byte
	}{
		{siblingPath, "web/windows/activities/1002.png", siblingContent},
		{plainPath, "web/images/plain.png", plainContent},
	} {
		row, present := shippedRows[want.catalogPath]
		if !present || row.Force != 0 || row.MD5 != md5Hex(want.body) || row.Size != int64(len(want.body)) {
			t.Fatalf("lazy row %s = %+v, found %v", want.catalogPath, row, present)
		}
		key, err := lazyKey(want.catalogPath)
		if err != nil {
			t.Fatal(err)
		}
		value := lazyValueOf(t, lazyMap, key)
		if value.MD5 != md5Hex(want.body) || value.Size != int64(len(want.body)) {
			t.Fatalf("lazy marker %s = %+v", want.catalogPath, value)
		}
		sidecarRow, present := sidecar[want.relative]
		if !present || sidecarRow.MD5 != md5Hex(want.body) {
			t.Fatalf("lazy sidecar row %s = %+v, found %v", want.relative, sidecarRow, present)
		}
	}
}

// TestLazyRefreshShipsActivityHeroBanners is OTA_SILENT_CSB_V1 amendment A2:
// every catalogue path under res/web/windows/activities/hero/ travels in the
// silent package as a force=1 row with a package entry and a /res sidecar row
// and no lazy marker, because Activity1002 probes the banner with io.exists and
// loads it with AssetLoader.loadSprite, which never calls AssetDownload.
func TestLazyRefreshShipsActivityHeroBanners(t *testing.T) {
	heroPath := "res/web/windows/activities/hero/activities_99990011.png"
	heroContent := []byte("activity hero bytes")
	lazyPath := "res/web/windows/activities/1002.png"
	lazyContent := []byte("sibling activity png bytes")
	rows := []catalogRow{
		assetRow(heroPath, strings.Repeat("a", 32), 4),
		assetRow(lazyPath, strings.Repeat("b", 32), 5),
	}
	delivered := []resSidecarEntry{{Path: "web/images/delivered.png", MD5: strings.Repeat("d", 32), Size: 1_000_000}}
	testCase := newLazyRefreshCase(t, rows, delivered)
	assetResFile(t, testCase.recoveredPath, "web/windows/activities/hero/activities_99990011.png", heroContent)
	assetResFile(t, testCase.recoveredPath, "web/windows/activities/1002.png", lazyContent)

	result := testCase.fixture.buildResult(t, testCase.input)
	if result.Report.Shipped != 1 || result.Report.ShippedBytes != int64(len(heroContent)) || result.Report.LazyRecovered != 1 {
		t.Fatalf("report = %+v", result.Report)
	}

	assembled := readAssembled(t, testCase.fixture.updates, result.Request)
	if got := zipEntry(t, assembled, "res/web/windows/activities/hero/activities_99990011.png"); !bytes.Equal(got, heroContent) {
		t.Fatal("the hero banner was not shipped at its first search path")
	}
	shippedRows := shippedCatalogRows(t, assembled)
	heroRow, found := shippedRows[heroPath]
	if !found || heroRow.Force != 1 || heroRow.MD5 != md5Hex(heroContent) || heroRow.Size != int64(len(heroContent)) {
		t.Fatalf("hero row = %+v, found %v", heroRow, found)
	}

	lazyMap := readLazyMap(t, testCase.fixture.updates, result.Request)
	heroKey, err := lazyKey(heroPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, marked := lazyMap[heroKey]; marked {
		t.Fatal("a directly shipped hero banner kept a lazy marker")
	}

	sidecar := readCodeSidecar(t, testCase.fixture.updates, result.Request)
	heroSidecar, found := sidecar["web/windows/activities/hero/activities_99990011.png"]
	if !found || heroSidecar.MD5 != md5Hex(heroContent) || heroSidecar.Size != int64(len(heroContent)) {
		t.Fatalf("hero sidecar row = %+v, found %v", heroSidecar, found)
	}

	lazyRow, present := shippedRows[lazyPath]
	if !present || lazyRow.Force != 0 || lazyRow.MD5 != md5Hex(lazyContent) || lazyRow.Size != int64(len(lazyContent)) {
		t.Fatalf("lazy row %s = %+v, found %v", lazyPath, lazyRow, present)
	}
	lazyKeyText, err := lazyKey(lazyPath)
	if err != nil {
		t.Fatal(err)
	}
	value := lazyValueOf(t, lazyMap, lazyKeyText)
	if value.MD5 != md5Hex(lazyContent) || value.Size != int64(len(lazyContent)) {
		t.Fatalf("lazy marker %s = %+v", lazyPath, value)
	}
	sidecarRow, present := sidecar["web/windows/activities/1002.png"]
	if !present || sidecarRow.MD5 != md5Hex(lazyContent) {
		t.Fatalf("lazy sidecar row = %+v, found %v", sidecarRow, present)
	}
}

// TestLazyRefreshRefusesOversizedCsbShipment is design item 2: the directly
// shipped bytes may not exceed 10% of the active assets release's bytes, and a
// refusal commits no artifact.
func TestLazyRefreshRefusesOversizedCsbShipment(t *testing.T) {
	requireLuaCompilers(t)
	extraCsb := []byte("a csb that is far larger than the delivered set")
	extraCsbPath := "res/web/windows/activities/normal_activity.csb"
	rows := []catalogRow{assetRow("res/web/images/delivered.png", strings.Repeat("d", 32), 1)}
	delivered := []resSidecarEntry{{Path: "web/images/delivered.png", MD5: strings.Repeat("d", 32), Size: 1}}
	testCase := newLazyRefreshCase(t, rows, delivered)
	assetResFile(t, testCase.recoveredPath, "web/windows/activities/normal_activity.csb", extraCsb)
	writeTestFile(t, filepath.Join(testCase.recoveredPath, extraCatalogueFile),
		[]byte("path,md5,size\n"+extraCsbPath+","+md5Hex(extraCsb)+","+strconv.Itoa(len(extraCsb))+"\n"))

	if _, err := Build(context.Background(), testCase.input); !errors.Is(err, ErrCatalogInvalid) {
		t.Fatalf("error = %v, want %v", err, ErrCatalogInvalid)
	}
	if entries, err := os.ReadDir(testCase.fixture.updates); err == nil && len(entries) > 0 {
		t.Fatalf("a refused build committed updates: %v", entries)
	}
}

// TestLazyRefreshDeliveredExtraIsForceOne is design item 2: an extra the ACTIVE
// assets release already delivered is a force=1 row (the client applies it from
// that package), so it gets no lazy marker and no code sidecar row because
// nothing is shipped for it; an extra it did not deliver keeps the force=0
// marker.
func TestLazyRefreshDeliveredExtraIsForceOne(t *testing.T) {
	deliveredContent := []byte("delivered")
	deliveredExtraPath := "res/web/windows/activities/normal_activity.csb"
	deliveredExtra := []byte("shadow bytes")
	undeliveredExtraPath := "res/web/sound/legacy2018/x/x_voice1.ogg"
	undeliveredExtra := []byte("voice bytes")
	rows := []catalogRow{assetRow("res/web/images/delivered.png", md5Hex(deliveredContent), int64(len(deliveredContent)))}
	delivered := []resSidecarEntry{
		{Path: "web/images/delivered.png", MD5: md5Hex(deliveredContent), Size: int64(len(deliveredContent))},
		{Path: deliveredExtraPath, MD5: md5Hex(deliveredExtra), Size: int64(len(deliveredExtra))},
	}
	testCase := newLazyRefreshCase(t, rows, delivered)
	assetResFile(t, testCase.recoveredPath, "web/windows/activities/normal_activity.csb", deliveredExtra)
	assetResFile(t, testCase.recoveredPath, "web/sound/legacy2018/x/x_voice1.ogg", undeliveredExtra)
	writeTestFile(t, filepath.Join(testCase.recoveredPath, extraCatalogueFile), []byte(
		"path,md5,size\n"+
			deliveredExtraPath+","+md5Hex(deliveredExtra)+","+strconv.Itoa(len(deliveredExtra))+"\n"+
			undeliveredExtraPath+","+md5Hex(undeliveredExtra)+","+strconv.Itoa(len(undeliveredExtra))+"\n"))

	result := testCase.fixture.buildResult(t, testCase.input)
	assembled := readAssembled(t, testCase.fixture.updates, result.Request)
	for _, file := range zipEntries(t, assembled) {
		if file.Name == "res/web/windows/activities/normal_activity.csb" {
			t.Fatal("a delivered extra was shipped again in the code package")
		}
	}
	var catalog []catalogRow
	if err := json.Unmarshal(zipEntry(t, assembled, "src_64/"+catalogMember), &catalog); err != nil {
		t.Fatal(err)
	}
	byPath := make(map[string]catalogRow, len(catalog))
	for _, row := range catalog {
		byPath[row.Path] = row
	}
	deliveredRow, found := byPath[deliveredExtraPath]
	if !found || deliveredRow.Force != 1 || deliveredRow.MD5 != md5Hex(deliveredExtra) || deliveredRow.Size != int64(len(deliveredExtra)) {
		t.Fatalf("delivered extra row = %+v, found %v", deliveredRow, found)
	}
	undeliveredRow, found := byPath[undeliveredExtraPath]
	if !found || undeliveredRow.Force != 0 || undeliveredRow.MD5 != md5Hex(undeliveredExtra) {
		t.Fatalf("undelivered extra row = %+v, found %v", undeliveredRow, found)
	}

	lazyMap := readLazyMap(t, testCase.fixture.updates, result.Request)
	deliveredKey, err := lazyKey(deliveredExtraPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, marked := lazyMap[deliveredKey]; marked {
		t.Fatal("a delivered extra kept a lazy marker")
	}
	undeliveredKey, err := lazyKey(undeliveredExtraPath)
	if err != nil {
		t.Fatal(err)
	}
	value := lazyValueOf(t, lazyMap, undeliveredKey)
	if value.MD5 != md5Hex(undeliveredExtra) || value.Size != int64(len(undeliveredExtra)) {
		t.Fatalf("undelivered extra marker = %+v", value)
	}

	sidecar := readCodeSidecar(t, testCase.fixture.updates, result.Request)
	if _, present := sidecar["web/windows/activities/normal_activity.csb"]; present {
		t.Fatal("a delivered extra with equal bytes reached the code sidecar")
	}
	row := sidecar["web/sound/legacy2018/x/x_voice1.ogg"]
	if row.MD5 != md5Hex(undeliveredExtra) || row.Size != int64(len(undeliveredExtra)) {
		t.Fatalf("undelivered extra sidecar row = %+v", row)
	}
}

// shippedCatalogRows indexes one ABI copy of the shipped version.json by path.
func shippedCatalogRows(t *testing.T, assembled []byte) map[string]catalogRow {
	t.Helper()
	var catalog []catalogRow
	if err := json.Unmarshal(zipEntry(t, assembled, "src_64/"+catalogMember), &catalog); err != nil {
		t.Fatalf("src_64/%s: %v", catalogMember, err)
	}
	rows := make(map[string]catalogRow, len(catalog))
	for _, row := range catalog {
		rows[row.Path] = row
	}
	return rows
}

// TestLazyRefreshReplacesDeliveredStockFile is OTA_SILENT_STOCK_REPLACE_V1
// clause 1 (x21): a delivered catalogue path whose recovered bytes differ travels
// in the silent package at its first search path whatever the extension, force=1 at
// the recovered md5 and size, with no lazy marker and a /res sidecar row at the
// shipped path (amendment A1.1); the report counts it in Replaced.
func TestLazyRefreshReplacesDeliveredStockFile(t *testing.T) {
	deliveredPath := "res/web/images/activities/1002.png"
	deliveredContent := []byte("403x136 stock tile")
	recoveredContent := []byte("recovered activity tile with other bytes")
	rows := []catalogRow{
		assetRow(deliveredPath, md5Hex(deliveredContent), int64(len(deliveredContent))),
		assetRow("res/web/images/untouched.png", strings.Repeat("b", 32), 7),
	}
	delivered := []resSidecarEntry{
		{Path: "web/images/activities/1002.png", MD5: md5Hex(deliveredContent), Size: 1_000_000},
	}
	testCase := newLazyRefreshCase(t, rows, delivered)
	assetResFile(t, testCase.recoveredPath, "web/images/activities/1002.png", recoveredContent)

	result := testCase.fixture.buildResult(t, testCase.input)
	if result.Report.Replaced != 1 || len(result.Report.ReplacedSample) != 1 || result.Report.ReplacedSample[0] != deliveredPath {
		t.Fatalf("replaced report = %+v", result.Report)
	}
	if result.Report.Shipped != 1 || result.Report.ShippedBytes != int64(len(recoveredContent)) || result.Report.LazyRecovered != 0 {
		t.Fatalf("report = %+v", result.Report)
	}

	assembled := readAssembled(t, testCase.fixture.updates, result.Request)
	if got := zipEntry(t, assembled, "res/web/images/activities/1002.png"); !bytes.Equal(got, recoveredContent) {
		t.Fatal("the recovered tile was not shipped at its first search path")
	}
	replacedRow, found := shippedCatalogRows(t, assembled)[deliveredPath]
	if !found || replacedRow.Force != 1 || replacedRow.MD5 != md5Hex(recoveredContent) || replacedRow.Size != int64(len(recoveredContent)) {
		t.Fatalf("replaced row = %+v, found %v", replacedRow, found)
	}
	key, err := lazyKey(deliveredPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, marked := readLazyMap(t, testCase.fixture.updates, result.Request)[key]; marked {
		t.Fatal("a replaced delivered row kept a lazy marker")
	}
	sidecar := readCodeSidecar(t, testCase.fixture.updates, result.Request)
	replacedSidecar, found := sidecar["web/images/activities/1002.png"]
	if !found || replacedSidecar.MD5 != md5Hex(recoveredContent) || replacedSidecar.Size != int64(len(recoveredContent)) {
		t.Fatalf("replaced row sidecar = %+v, found %v", replacedSidecar, found)
	}
	if _, advertised := sidecar["web/images/untouched.png"]; advertised {
		t.Fatal("an unrecovered row reached the code sidecar")
	}
	if len(sidecar) != 1 {
		t.Fatalf("code sidecar = %+v", sidecar)
	}
}

// TestLazyRefreshKeepsDeliveredFileWithIdenticalBytes is
// OTA_SILENT_STOCK_REPLACE_V1 clause 3: a delivered path whose recovered bytes
// equal the delivered bytes stays exactly as the assets release delivered it.
func TestLazyRefreshKeepsDeliveredFileWithIdenticalBytes(t *testing.T) {
	deliveredPath := "res/web/images/activities/1021.png"
	content := []byte("stock tile bytes")
	rows := []catalogRow{
		assetRow(deliveredPath, md5Hex(content), int64(len(content))),
		assetRow("res/web/images/untouched.png", strings.Repeat("b", 32), 7),
	}
	delivered := []resSidecarEntry{
		{Path: "web/images/activities/1021.png", MD5: md5Hex(content), Size: int64(len(content))},
	}
	testCase := newLazyRefreshCase(t, rows, delivered)
	assetResFile(t, testCase.recoveredPath, "web/images/activities/1021.png", content)

	result := testCase.fixture.buildResult(t, testCase.input)
	if result.Report.Replaced != 0 || result.Report.Shipped != 0 || result.Report.ShippedBytes != 0 || len(result.Report.ReplacedSample) != 0 {
		t.Fatalf("report = %+v", result.Report)
	}

	assembled := readAssembled(t, testCase.fixture.updates, result.Request)
	for _, file := range zipEntries(t, assembled) {
		if file.Name == "res/web/images/activities/1021.png" {
			t.Fatal("a delivered file with equal bytes was shipped again")
		}
	}
	unchanged, found := shippedCatalogRows(t, assembled)[deliveredPath]
	if !found || unchanged.Force != 0 || unchanged.MD5 != md5Hex(content) || unchanged.Size != int64(len(content)) {
		t.Fatalf("delivered row = %+v, found %v", unchanged, found)
	}
}

// TestLazyRefreshShipsDeliveredExtraReplacement is OTA_SILENT_STOCK_REPLACE_V1
// clause 2: an extra-catalogue row on a delivered path whose bytes differ ships
// in the silent package as force=1 with no marker and a /res sidecar row at the
// shipped path (amendment A1.1).
func TestLazyRefreshShipsDeliveredExtraReplacement(t *testing.T) {
	extraPath := "res/web/images/activities/1030.png"
	deliveredContent := []byte("delivered extra bytes")
	extraContent := []byte("recovered extra bytes with another md5")
	rows := []catalogRow{assetRow("res/web/images/untouched.png", strings.Repeat("b", 32), 7)}
	delivered := []resSidecarEntry{
		{Path: "web/images/activities/1030.png", MD5: md5Hex(deliveredContent), Size: 1_000_000},
	}
	testCase := newLazyRefreshCase(t, rows, delivered)
	assetResFile(t, testCase.recoveredPath, "web/images/activities/1030.png", extraContent)
	writeTestFile(t, filepath.Join(testCase.recoveredPath, extraCatalogueFile),
		[]byte("path,md5,size\n"+extraPath+","+md5Hex(extraContent)+","+strconv.Itoa(len(extraContent))+"\n"))

	result := testCase.fixture.buildResult(t, testCase.input)
	if result.Report.Replaced != 1 || len(result.Report.ReplacedSample) != 1 || result.Report.ReplacedSample[0] != extraPath {
		t.Fatalf("replaced report = %+v", result.Report)
	}
	if result.Report.Shipped != 1 || result.Report.ShippedBytes != int64(len(extraContent)) {
		t.Fatalf("report = %+v", result.Report)
	}

	assembled := readAssembled(t, testCase.fixture.updates, result.Request)
	if got := zipEntry(t, assembled, "res/web/images/activities/1030.png"); !bytes.Equal(got, extraContent) {
		t.Fatal("the replaced extra was not shipped at its first search path")
	}
	replacedRow, found := shippedCatalogRows(t, assembled)[extraPath]
	if !found || replacedRow.Force != 1 || replacedRow.MD5 != md5Hex(extraContent) || replacedRow.Size != int64(len(extraContent)) {
		t.Fatalf("replaced extra row = %+v, found %v", replacedRow, found)
	}
	key, err := lazyKey(extraPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, marked := readLazyMap(t, testCase.fixture.updates, result.Request)[key]; marked {
		t.Fatal("a replaced delivered extra kept a lazy marker")
	}
	sidecar := readCodeSidecar(t, testCase.fixture.updates, result.Request)
	row, found := sidecar["web/images/activities/1030.png"]
	if !found || row.MD5 != md5Hex(extraContent) || row.Size != int64(len(extraContent)) {
		t.Fatalf("replaced extra sidecar row = %+v, found %v", row, found)
	}
	if _, advertised := sidecar["web/images/untouched.png"]; advertised {
		t.Fatal("an unrecovered row reached the code sidecar")
	}
	if len(sidecar) != 1 {
		t.Fatalf("code sidecar = %+v", sidecar)
	}
}

// TestLazyRefreshRefusesOversizedDeliveredReplacement is
// OTA_SILENT_STOCK_REPLACE_V1 clause 4: replacement bytes count toward the 10%
// bound, so a replacement that pushes the silent package over it fails closed and
// commits no artifact.
func TestLazyRefreshRefusesOversizedDeliveredReplacement(t *testing.T) {
	requireLuaCompilers(t)
	deliveredPath := "res/web/images/activities/1002.png"
	recoveredContent := bytes.Repeat([]byte("x"), 50)
	rows := []catalogRow{assetRow(deliveredPath, strings.Repeat("a", 32), 3)}
	delivered := []resSidecarEntry{
		{Path: "web/images/activities/1002.png", MD5: strings.Repeat("d", 32), Size: 100},
	}
	testCase := newLazyRefreshCase(t, rows, delivered)
	assetResFile(t, testCase.recoveredPath, "web/images/activities/1002.png", recoveredContent)

	if _, err := Build(context.Background(), testCase.input); !errors.Is(err, ErrCatalogInvalid) {
		t.Fatalf("error = %v, want %v", err, ErrCatalogInvalid)
	}
	if entries, err := os.ReadDir(testCase.fixture.updates); err == nil && len(entries) > 0 {
		t.Fatalf("a refused build committed updates: %v", entries)
	}
}
