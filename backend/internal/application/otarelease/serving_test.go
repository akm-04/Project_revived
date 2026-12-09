package otarelease

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"

	domain "gxb.local/backend/v2/internal/domain/otarelease"
	"gxb.local/backend/v2/internal/foundation/clock"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const servingSHA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

func md5Hex(data []byte) string {
	sum := md5.Sum(data)
	return hex.EncodeToString(sum[:])
}

func servingRow(t *testing.T, version string, lane domain.Lane, volumeSize int64, manifestPaths []string) domain.RawRelease {
	t.Helper()
	name := version + "-" + servingSHA[:12] + ".zip.001"
	volumes, err := json.Marshal([]domain.PackageVolume{{Name: name, Size: volumeSize, MD5: md5Hex([]byte("volume")), SHA256: servingSHA}})
	if err != nil {
		t.Fatal(err)
	}
	files := make([]domain.ManifestEntry, 0, len(manifestPaths))
	for _, manifestPath := range manifestPaths {
		files = append(files, domain.ManifestEntry{Path: manifestPath, Size: 1, MD5: md5Hex([]byte(manifestPath))})
	}
	manifest, err := json.Marshal(map[string]any{"files": files})
	if err != nil {
		t.Fatal(err)
	}
	return domain.RawRelease{
		Version: version, Lane: string(lane), State: string(domain.StateActive),
		PackageFiles: volumes, TotalSize: volumeSize, MD5: md5Hex([]byte("zip")), SHA256: servingSHA, Manifest: manifest,
	}
}

func volumeName(version string) string {
	return version + "-" + servingSHA[:12] + ".zip.001"
}

type servingFixture struct {
	root     string
	res      string
	rows     []domain.RawRelease
	ledger   *Ledger
	captures *captureLedgerStore
	serving  *Serving
	asset    []byte
	assetKey string
}

type captureLedgerStore struct {
	served []ServedCount
	misses []MissRecord
}

func (c *captureLedgerStore) FlushTx(_ context.Context, _ tx.Tx, served []ServedCount, misses []MissRecord) error {
	c.served = append(c.served, served...)
	c.misses = append(c.misses, misses...)
	return nil
}

type fakeTag int64

func (t fakeTag) RowsAffected() int64 { return int64(t) }

type fakeRow struct{}

func (fakeRow) Scan(...any) error { return errors.New("unexpected query") }

type fakeTx struct{}

func (fakeTx) QueryRow(context.Context, string, ...any) tx.Row             { return fakeRow{} }
func (fakeTx) Exec(context.Context, string, ...any) (tx.CommandTag, error) { return fakeTag(0), nil }
func (fakeTx) Commit(context.Context) error                                { return nil }
func (fakeTx) Rollback(context.Context) error                              { return nil }

type fakeDB struct{}

func (fakeDB) Begin(context.Context, tx.Options) (tx.Tx, error) { return fakeTx{}, nil }

func testSettings(lazyFetch domain.LazyFetch, resPath string) domain.Settings {
	settings := domain.DefaultSettings()
	settings.LazyFetch = lazyFetch
	settings.ResPath = resPath
	return settings
}

func newServingFixture(t *testing.T, release domain.RawRelease, asset []byte) servingFixture {
	t.Helper()
	root := t.TempDir()
	res := t.TempDir()
	releasePath := filepath.Join(root, "updates", string(domain.Lane(release.Lane)))
	if err := os.MkdirAll(releasePath, 0o755); err != nil {
		t.Fatal(err)
	}
	volume, err := os.OpenFile(filepath.Join(releasePath, volumeName(release.Version)), os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	size := release.TotalSize
	if _, err := volume.Write(bytes.Repeat([]byte("v"), int(size))); err != nil {
		volume.Close()
		t.Fatal(err)
	}
	volume.Close()
	assetPath := filepath.Join(res, "res", "web", "a.png")
	if err := os.MkdirAll(filepath.Dir(assetPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(assetPath, asset, 0o644); err != nil {
		t.Fatal(err)
	}
	sidecar := map[string]any{"entries": []resAsset{
		{Path: "res/web/a.png", MD5: md5Hex(asset), Size: int64(len(asset))},
		{Path: "res/web/a.png", MD5: md5Hex([]byte("wrong")), Size: int64(len(asset))},
	}}
	data, err := json.Marshal(sidecar)
	if err != nil {
		t.Fatal(err)
	}
	base := strings.TrimSuffix(volumeName(release.Version), ".001")
	if err := os.WriteFile(filepath.Join(releasePath, base+".res.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	captures := &captureLedgerStore{}
	ledger := NewLedger(tx.Runner{DB: fakeDB{}}, operation.Factory{Clock: clock.System{}}, captures)
	rows := []domain.RawRelease{release}
	return servingFixture{
		root: root, res: res, rows: rows, ledger: ledger, captures: captures,
		serving: &Serving{
			Load: func(context.Context) ([]domain.RawRelease, error) { return rows, nil },
			Root: root, Settings: NewSettingsValue(testSettings(domain.LazyFetchOn, res)),
			PublicEngineURL: "https://engine.example", Ledger: ledger,
		},
		asset: asset, assetKey: "a.png." + md5Hex(asset),
	}
}

func TestServingOpenVolumeOnlyServesActiveNames(t *testing.T) {
	fixture := newServingFixture(t, servingRow(t, "1.631.1", domain.LaneAssets, 12, []string{"src_64/app/a.lua"}), []byte("asset"))
	file, _, servable, err := fixture.serving.OpenVolume(context.Background(), "assets", volumeName("1.631.1"))
	if err != nil || !servable {
		t.Fatalf("servable=%v err=%v", servable, err)
	}
	data, err := io.ReadAll(file)
	file.Close()
	if err != nil || len(data) != 12 {
		t.Fatalf("data len=%d err=%v", len(data), err)
	}
	for _, test := range []struct{ lane, name string }{
		{"code", volumeName("1.631.1")},
		{"assets", "../settings.json"},
		{"assets", "other.zip.001"},
		{"unknown", volumeName("1.631.1")},
	} {
		if _, _, servable, err := fixture.serving.OpenVolume(context.Background(), test.lane, test.name); err != nil || servable {
			t.Fatalf("%s/%s servable=%v err=%v", test.lane, test.name, servable, err)
		}
	}
}

func TestServingOpenResourceHitMissAndMismatch(t *testing.T) {
	fixture := newServingFixture(t, servingRow(t, "1.631.1", domain.LaneAssets, 12, []string{"src_64/app/a.lua"}), []byte("asset"))
	file, _, resourcePath, servable, err := fixture.serving.OpenResource(context.Background(), fixture.assetKey)
	if err != nil || !servable || resourcePath != "res/web/a.png" {
		t.Fatalf("servable=%v path=%q err=%v", servable, resourcePath, err)
	}
	data, err := io.ReadAll(file)
	file.Close()
	if err != nil || string(data) != "asset" {
		t.Fatalf("data=%q err=%v", data, err)
	}

	if _, _, _, servable, err := fixture.serving.OpenResource(context.Background(), "unknown.png."+md5Hex([]byte("x"))); err != nil || servable {
		t.Fatalf("unknown key servable=%v err=%v", servable, err)
	}
	if _, _, _, servable, err := fixture.serving.OpenResource(context.Background(), "a.png."+md5Hex([]byte("wrong"))); err != nil || servable {
		t.Fatalf("mismatched key servable=%v err=%v", servable, err)
	}
	if _, _, _, servable, _ := fixture.serving.OpenResource(context.Background(), fixture.assetKey); !servable {
		t.Fatal("second hit failed")
	}
	if err := fixture.ledger.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(fixture.captures.served) != 1 || fixture.captures.served[0].Path != "res/web/a.png" || fixture.captures.served[0].Hits != 2 {
		t.Fatalf("served=%+v", fixture.captures.served)
	}
	if len(fixture.captures.misses) != 2 {
		t.Fatalf("misses=%+v", fixture.captures.misses)
	}
	foundMismatch := false
	for _, miss := range fixture.captures.misses {
		if miss.Path == "res/web/a.png" && miss.MD5 == md5Hex([]byte("wrong")) {
			foundMismatch = true
		}
	}
	if !foundMismatch {
		t.Fatalf("mismatch miss not recorded: %+v", fixture.captures.misses)
	}
}

func TestServingMissLogsOncePerPath(t *testing.T) {
	fixture := newServingFixture(t, servingRow(t, "1.631.1", domain.LaneAssets, 12, []string{"src_64/app/a.lua"}), []byte("asset"))
	var output bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&output)
	defer log.SetOutput(previous)
	for range 3 {
		if _, _, _, servable, _ := fixture.serving.OpenResource(context.Background(), "missing.png."+md5Hex([]byte("x"))); servable {
			t.Fatal("missing resource served")
		}
	}
	if got := strings.Count(output.String(), "ota asset miss:"); got != 1 {
		t.Fatalf("miss log lines=%d:\n%s", got, output.String())
	}
	if err := fixture.ledger.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(fixture.captures.misses) != 1 || fixture.captures.misses[0].Hits != 3 {
		t.Fatalf("misses=%+v", fixture.captures.misses)
	}
}

func TestServingResDownloadURLRules(t *testing.T) {
	codeOnly := newServingFixture(t, servingRow(t, "1.631.2", domain.LaneCode, 12, []string{"src_64/app/a.lua"}), []byte("asset"))
	codeOnly.serving.Settings = NewSettingsValue(testSettings(domain.LazyFetchAuto, codeOnly.res))
	if url, err := codeOnly.serving.ResDownloadURL(context.Background()); err != nil || url != "" {
		t.Fatalf("auto without assets url=%q err=%v", url, err)
	}
	assets := newServingFixture(t, servingRow(t, "1.631.1", domain.LaneAssets, 12, []string{"src_64/app/a.lua"}), []byte("asset"))
	assets.serving.Settings = NewSettingsValue(testSettings(domain.LazyFetchAuto, assets.res))
	if url, err := assets.serving.ResDownloadURL(context.Background()); err != nil || url != "https://engine.example/res/" {
		t.Fatalf("auto with assets url=%q err=%v", url, err)
	}
	off := NewSettingsValue(testSettings(domain.LazyFetchOff, assets.res))
	assets.serving.Settings = off
	if url, err := assets.serving.ResDownloadURL(context.Background()); err != nil || url != "" {
		t.Fatalf("off url=%q err=%v", url, err)
	}
	noPath := NewSettingsValue(testSettings(domain.LazyFetchOn, ""))
	assets.serving.Settings = noPath
	if url, err := assets.serving.ResDownloadURL(context.Background()); err != nil || url != "" {
		t.Fatalf("no res_path url=%q err=%v", url, err)
	}
}

func TestServingResDownloadURLRequiresIndexAndReadablePath(t *testing.T) {
	assets := newServingFixture(t, servingRow(t, "1.631.1", domain.LaneAssets, 12, []string{"src_64/app/a.lua"}), []byte("asset"))
	assets.serving.Settings = NewSettingsValue(testSettings(domain.LazyFetchAuto, assets.res))
	if url, err := assets.serving.ResDownloadURL(context.Background()); err != nil || url != "https://engine.example/res/" {
		t.Fatalf("with sidecar url=%q err=%v", url, err)
	}

	sidecar := filepath.Join(assets.root, "updates", "assets", strings.TrimSuffix(volumeName("1.631.1"), ".001")+".res.json")
	if err := os.Remove(sidecar); err != nil {
		t.Fatal(err)
	}
	if err := assets.serving.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if url, err := assets.serving.ResDownloadURL(context.Background()); err != nil || url != "" {
		t.Fatalf("missing sidecar url=%q err=%v", url, err)
	}

	moved := newServingFixture(t, servingRow(t, "1.631.2", domain.LaneAssets, 12, []string{"src_64/app/a.lua"}), []byte("asset"))
	moved.serving.Settings = NewSettingsValue(testSettings(domain.LazyFetchAuto, moved.res))
	if err := os.Rename(moved.res, moved.res+"-moved"); err != nil {
		t.Fatal(err)
	}
	if err := moved.serving.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if url, err := moved.serving.ResDownloadURL(context.Background()); err != nil || url != "" {
		t.Fatalf("moved res_path url=%q err=%v", url, err)
	}
}

func TestServingOpenResourceRefusesWhenLazyFetchIsOff(t *testing.T) {
	fixture := newServingFixture(t, servingRow(t, "1.631.1", domain.LaneAssets, 12, []string{"src_64/app/a.lua"}), []byte("asset"))
	fixture.serving.Settings = NewSettingsValue(testSettings(domain.LazyFetchOff, fixture.res))
	if _, _, _, servable, err := fixture.serving.OpenResource(context.Background(), fixture.assetKey); err != nil || servable {
		t.Fatalf("lazy_fetch off served the asset: servable=%v err=%v", servable, err)
	}
}

func TestServingVerifiedMD5EvictsOneEntryAndKeepsHits(t *testing.T) {
	fixture := newServingFixture(t, servingRow(t, "1.631.1", domain.LaneAssets, 12, []string{"src_64/app/a.lua"}), []byte("asset"))
	assetPath := filepath.Join(fixture.res, "res", "web", "a.png")
	file, err := os.Open(assetPath)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		t.Fatal(err)
	}
	serving := fixture.serving
	serving.md5Cache = map[md5CacheKey]string{}
	for index := range maxMD5CacheEntries {
		serving.md5Cache[md5CacheKey{path: fmt.Sprintf("filler-%d", index)}] = "filler"
	}
	want := md5Hex(fixture.asset)
	if got, err := serving.verifiedMD5(file, assetPath, info); err != nil || got != want {
		t.Fatalf("first digest=%q err=%v want=%q", got, err, want)
	}
	if len(serving.md5Cache) != maxMD5CacheEntries {
		t.Fatalf("cache cleared wholesale: entries=%d want=%d", len(serving.md5Cache), maxMD5CacheEntries)
	}
	if again, err := serving.verifiedMD5(file, assetPath, info); err != nil || again != want {
		t.Fatalf("cached digest=%q err=%v want=%q", again, err, want)
	}
	if len(serving.md5Cache) != maxMD5CacheEntries {
		t.Fatalf("hit changed the cache size: entries=%d", len(serving.md5Cache))
	}
}

// TestServingNewestSidecarWinsForOnePath indexes two active releases whose
// sidecars give one path different md5s; only the newest release's row serves
// (L4f silent lazy refresh).
func TestServingNewestSidecarWinsForOnePath(t *testing.T) {
	root := t.TempDir()
	res := t.TempDir()
	content := []byte("newest bytes")
	assetPath := filepath.Join(res, "res", "web", "a.png")
	if err := os.MkdirAll(filepath.Dir(assetPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(assetPath, content, 0o644); err != nil {
		t.Fatal(err)
	}
	oldMD5 := md5Hex([]byte("old"))
	newMD5 := md5Hex(content)
	assetsRow := servingRow(t, "1.631.1", domain.LaneAssets, 12, nil)
	codeRow := servingRow(t, "1.631.2", domain.LaneCode, 12, nil)
	for _, release := range []domain.RawRelease{assetsRow, codeRow} {
		directory := filepath.Join(root, "updates", release.Lane)
		if err := os.MkdirAll(directory, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(directory, volumeName(release.Version)), bytes.Repeat([]byte("v"), 12), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeSidecar := func(release domain.RawRelease, asset resAsset) {
		encoded, err := json.Marshal(resSidecar{Entries: []resAsset{asset}})
		if err != nil {
			t.Fatal(err)
		}
		base := strings.TrimSuffix(volumeName(release.Version), ".001")
		if err := os.WriteFile(filepath.Join(root, "updates", release.Lane, base+".res.json"), encoded, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeSidecar(assetsRow, resAsset{Path: "res/web/a.png", MD5: oldMD5, Size: 3})
	writeSidecar(codeRow, resAsset{Path: "res/web/a.png", MD5: newMD5, Size: int64(len(content))})

	rows := []domain.RawRelease{assetsRow, codeRow}
	settings := testSettings(domain.LazyFetchOn, res)
	settings.RecoveredResPath = res
	serving := &Serving{
		Load:     func(context.Context) ([]domain.RawRelease, error) { return rows, nil },
		Root:     root,
		Settings: NewSettingsValue(settings),
	}
	if err := serving.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	snapshot, err := serving.current(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshot.resources["a.png."+newMD5]) != 1 {
		t.Fatalf("the newest md5 was not indexed: %v", snapshot.resources)
	}
	if len(snapshot.resources["a.png."+oldMD5]) != 0 {
		t.Fatalf("the older sidecar row is still indexed: %v", snapshot.resources)
	}
	file, _, _, servable, err := serving.OpenResource(context.Background(), "a.png."+newMD5)
	if err != nil || !servable {
		t.Fatalf("servable=%v err=%v", servable, err)
	}
	defer file.Close()
	got, err := io.ReadAll(file)
	if err != nil || !bytes.Equal(got, content) {
		t.Fatalf("served %q err=%v", got, err)
	}
}

func TestServingOpenResourceRejectsSymlinkEscape(t *testing.T) {
	fixture := newServingFixture(t, servingRow(t, "1.631.1", domain.LaneAssets, 12, []string{"src_64/app/a.lua"}), []byte("asset"))
	secret := []byte("outside-the-res-folder")
	outsideDirectory := t.TempDir()
	outsidePath := filepath.Join(outsideDirectory, "secret.png")
	if err := os.WriteFile(outsidePath, secret, 0o644); err != nil {
		t.Fatal(err)
	}
	linkPath := filepath.Join(fixture.res, "res", "web", "escape.png")
	if err := os.Symlink(outsidePath, linkPath); err != nil {
		t.Fatal(err)
	}
	sidecar, err := json.Marshal(map[string]any{"entries": []resAsset{{Path: "res/web/escape.png", MD5: md5Hex(secret), Size: int64(len(secret))}}})
	if err != nil {
		t.Fatal(err)
	}
	sidecarPath := filepath.Join(fixture.root, "updates", "assets", strings.TrimSuffix(volumeName("1.631.1"), ".001")+".res.json")
	if err := os.WriteFile(sidecarPath, sidecar, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := fixture.serving.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, _, _, servable, err := fixture.serving.OpenResource(context.Background(), "escape.png."+md5Hex(secret)); err != nil || servable {
		t.Fatalf("symlink escape served: servable=%v err=%v", servable, err)
	}
}

// TestServingSplitsCodeAndAssetRoots is OA-9 item 2: a code release's /res row
// resolves under recovered_res_path, an assets release's row under res_path, and
// neither resolves or escapes through the other root.
func TestServingSplitsCodeAndAssetRoots(t *testing.T) {
	root := t.TempDir()
	resPath := t.TempDir()
	recoveredPath := t.TempDir()
	write := func(directory, relative string, content []byte) string {
		t.Helper()
		full := filepath.Join(directory, filepath.FromSlash(relative))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, content, 0o644); err != nil {
			t.Fatal(err)
		}
		return full
	}
	assetContent := []byte("asset bytes")
	recoveredContent := []byte("recovered bytes")
	resOnlyContent := []byte("res_path only")
	write(resPath, "res/web/asset.png", assetContent)
	write(recoveredPath, "res/web/recovered.png", recoveredContent)
	write(resPath, "res/web/codeonly.png", resOnlyContent)

	secret := []byte("outside every root")
	outsidePath := write(t.TempDir(), "secret.png", secret)
	link := func(directory, relative, target string) {
		t.Helper()
		full := filepath.Join(directory, filepath.FromSlash(relative))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, full); err != nil {
			t.Fatal(err)
		}
	}
	link(resPath, "res/web/asset-escape.png", outsidePath)
	link(recoveredPath, "res/web/code-escape.png", outsidePath)

	assetsRow := servingRow(t, "1.631.1", domain.LaneAssets, 12, nil)
	codeRow := servingRow(t, "1.631.2", domain.LaneCode, 12, nil)
	writeSidecar := func(release domain.RawRelease, entries []resAsset) {
		t.Helper()
		directory := filepath.Join(root, "updates", release.Lane)
		if err := os.MkdirAll(directory, 0o755); err != nil {
			t.Fatal(err)
		}
		encoded, err := json.Marshal(resSidecar{Entries: entries})
		if err != nil {
			t.Fatal(err)
		}
		base := strings.TrimSuffix(volumeName(release.Version), ".001")
		if err := os.WriteFile(filepath.Join(directory, base+".res.json"), encoded, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeSidecar(assetsRow, []resAsset{
		{Path: "res/web/asset.png", MD5: md5Hex(assetContent), Size: int64(len(assetContent))},
		{Path: "res/web/asset-escape.png", MD5: md5Hex(secret), Size: int64(len(secret))},
	})
	writeSidecar(codeRow, []resAsset{
		{Path: "res/web/recovered.png", MD5: md5Hex(recoveredContent), Size: int64(len(recoveredContent))},
		{Path: "res/web/codeonly.png", MD5: md5Hex(resOnlyContent), Size: int64(len(resOnlyContent))},
		{Path: "res/web/code-escape.png", MD5: md5Hex(secret), Size: int64(len(secret))},
	})
	settings := domain.DefaultSettings()
	settings.LazyFetch = domain.LazyFetchOn
	settings.ResPath = resPath
	settings.RecoveredResPath = recoveredPath
	rows := []domain.RawRelease{assetsRow, codeRow}
	serving := &Serving{
		Load:     func(context.Context) ([]domain.RawRelease, error) { return rows, nil },
		Root:     root,
		Settings: NewSettingsValue(settings),
	}
	if err := serving.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	served := func(key string) (string, bool) {
		t.Helper()
		file, _, _, found, err := serving.OpenResource(context.Background(), key)
		if err != nil {
			t.Fatalf("%s: %v", key, err)
		}
		if !found {
			return "", false
		}
		defer file.Close()
		content, err := io.ReadAll(file)
		if err != nil {
			t.Fatal(err)
		}
		return string(content), true
	}
	if content, found := served("asset.png." + md5Hex(assetContent)); !found || content != string(assetContent) {
		t.Fatalf("the assets row was not served from res_path: %q found=%v", content, found)
	}
	if content, found := served("recovered.png." + md5Hex(recoveredContent)); !found || content != string(recoveredContent) {
		t.Fatalf("the code row was not served from recovered_res_path: %q found=%v", content, found)
	}
	if _, found := served("codeonly.png." + md5Hex(resOnlyContent)); found {
		t.Fatal("a code row resolved under res_path")
	}
	if _, found := served("asset-escape.png." + md5Hex(secret)); found {
		t.Fatal("an assets row escaped res_path")
	}
	if _, found := served("code-escape.png." + md5Hex(secret)); found {
		t.Fatal("a code row escaped recovered_res_path")
	}
}

func TestServingCovers(t *testing.T) {
	fixture := newServingFixture(t, servingRow(t, "1.631.2", domain.LaneCode, 12, []string{"src_64/app/a.lua"}), []byte("asset"))
	settings := testSettings(domain.LazyFetchOn, fixture.res)
	settings.RecoveredResPath = fixture.res
	fixture.serving.Settings = NewSettingsValue(settings)
	covered := domain.CoversRequest{
		ClientPaths:    []string{"src_64/app/a.lua"},
		LazyAssets:     []domain.LazyAsset{{Path: "res/web/a.png", MD5: md5Hex(fixture.asset)}},
		MinCodeVersion: "1.631.1",
	}
	result, err := fixture.serving.Covers(context.Background(), covered)
	if err != nil || result.Status != domain.CoversCovered {
		t.Fatalf("covered result=%+v err=%v", result, err)
	}
	missingPath := covered
	missingPath.ClientPaths = []string{"src_64/app/missing.lua"}
	if result, err = fixture.serving.Covers(context.Background(), missingPath); err != nil || result.Status != domain.CoversMissing || len(result.MissingClientPaths) != 1 {
		t.Fatalf("missing path result=%+v err=%v", result, err)
	}
	missingAsset := covered
	missingAsset.LazyAssets = []domain.LazyAsset{{Path: "res/web/missing.png", MD5: md5Hex([]byte("missing"))}}
	if result, err = fixture.serving.Covers(context.Background(), missingAsset); err != nil || len(result.MissingLazyAssets) != 1 {
		t.Fatalf("missing asset result=%+v err=%v", result, err)
	}
	tooOld := covered
	tooOld.MinCodeVersion = "1.632.0"
	if result, err = fixture.serving.Covers(context.Background(), tooOld); err != nil || result.MissingCodeVersion != "1.632.0" {
		t.Fatalf("code too old result=%+v err=%v", result, err)
	}
}

func TestVerifyActiveVolumes(t *testing.T) {
	fixture := newServingFixture(t, servingRow(t, "1.631.1", domain.LaneAssets, 12, []string{"src_64/app/a.lua"}), []byte("asset"))
	releases, err := domain.ParseReleases(fixture.rows)
	if err != nil {
		t.Fatal(err)
	}
	if err := VerifyActiveVolumes(releases, fixture.root); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(fixture.root, "updates", "assets", volumeName("1.631.1"))
	if err := os.Remove(missing); err != nil {
		t.Fatal(err)
	}
	err = VerifyActiveVolumes(releases, fixture.root)
	if err == nil || !strings.Contains(err.Error(), "1.631.1") || !strings.Contains(err.Error(), volumeName("1.631.1")) {
		t.Fatalf("missing volume err=%v", err)
	}
	sizeRow := fixture.rows[0]
	volumes, _ := json.Marshal([]domain.PackageVolume{{Name: volumeName("1.631.1"), Size: 11, MD5: md5Hex([]byte("volume")), SHA256: servingSHA}})
	sizeRow.PackageFiles = volumes
	sizeRow.TotalSize = 11
	shorterReleases, err := domain.ParseReleases([]domain.RawRelease{sizeRow})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(missing, bytes.Repeat([]byte("v"), 12), 0o644); err != nil {
		t.Fatal(err)
	}
	err = VerifyActiveVolumes(shorterReleases, fixture.root)
	if err == nil || !strings.Contains(err.Error(), "registered 11") {
		t.Fatalf("size mismatch err=%v", err)
	}
}

func TestActivityBannerServesVerifiedActivityArtOnly(t *testing.T) {
	root := t.TempDir()
	res := t.TempDir()
	release := servingRow(t, "1.631.1", domain.LaneAssets, 12, []string{"src_64/app/a.lua"})
	releasePath := filepath.Join(root, "updates", string(domain.LaneAssets))
	if err := os.MkdirAll(releasePath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(releasePath, volumeName(release.Version)), bytes.Repeat([]byte("v"), 12), 0o644); err != nil {
		t.Fatal(err)
	}
	banner := []byte("banner-bytes")
	bannerPath := filepath.Join(res, "res", "web", "images", "activities", "1185.png")
	if err := os.MkdirAll(filepath.Dir(bannerPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bannerPath, banner, 0o644); err != nil {
		t.Fatal(err)
	}
	sidecar := map[string]any{"entries": []resAsset{
		{Path: "res/web/images/activities/1185.png", MD5: md5Hex(banner), Size: int64(len(banner))},
		{Path: "res/web/images/activities/1186.png", MD5: md5Hex([]byte("missing")), Size: 7},
	}}
	data, err := json.Marshal(sidecar)
	if err != nil {
		t.Fatal(err)
	}
	base := strings.TrimSuffix(volumeName(release.Version), ".001")
	if err := os.WriteFile(filepath.Join(releasePath, base+".res.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	rows := []domain.RawRelease{release}
	serving := &Serving{
		Load: func(context.Context) ([]domain.RawRelease, error) { return rows, nil },
		Root: root, Settings: NewSettingsValue(testSettings(domain.LazyFetchOn, res)),
		PublicEngineURL: "http://engine.example",
	}
	picture, small, ok := serving.ActivityBanner(context.Background(), 1185)
	if !ok {
		t.Fatal("a verified activity banner must be returned")
	}
	if picture != "http://engine.example/res/1185.png."+md5Hex(banner) {
		t.Fatalf("picture = %q", picture)
	}
	if small != picture {
		t.Fatalf("a missing variant falls back to the banner: %q", small)
	}
	if _, _, ok := serving.ActivityBanner(context.Background(), 1186); ok {
		t.Fatal("an unverified banner must not be returned")
	}
	if _, _, ok := serving.ActivityBanner(context.Background(), 1187); ok {
		t.Fatal("an unrecovered banner must not be returned")
	}
}
