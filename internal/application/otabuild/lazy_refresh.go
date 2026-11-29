package otabuild

import (
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gxb.local/backend/v2/internal/domain/otarelease"
)

// silentShippedExtensions is the file kinds a silent code release ships
// directly instead of through a lazy marker: cocos CSLoader loads .csb files and
// never calls AssetDownload (LQ-30). Extend only with a client-loading proof.
var silentShippedExtensions = []string{".csb"}

// silentShippedPathPrefixes is the catalogue folders a silent code release
// ships directly whatever the extension. Every activity window loads its title
// picture with AssetLoader.loadSprite, which reads only the sprite frame cache
// and never calls AssetDownload
// (tmp/virtualclient/src_64/app/windows/activities/ActivityNormal.lua:26-27;
// also Activity1001:29-30, 1018:32-33, 1019:20-23, 1038:32-33, 1065:57-58,
// 1089:35-36, 1093:39-40, 1095:27-28 and 1123:23-24), so a lazy title marker is
// never fetched and no title picture ever appears (OTA_SILENT_CSB_V1 amendment
// A1). An event hero banner is probed with io.exists and loaded with
// AssetLoader.loadSprite the same way (Activity1002.lua:27-33), so its folder
// ships directly too (amendment A2). Extend only with a client-loading proof.
var silentShippedPathPrefixes = []string{"res/web/windows/activities/title/", "res/web/windows/activities/hero/"}

func shippedInSilentRelease(catalogPath string) bool {
	for _, prefix := range silentShippedPathPrefixes {
		if strings.HasPrefix(catalogPath, prefix) {
			return true
		}
	}
	for _, extension := range silentShippedExtensions {
		if strings.HasSuffix(catalogPath, extension) {
			return true
		}
	}
	return false
}

// lazyRefreshPackage rebuilds the code lane's lazyFile.json with the assets
// lane's own rule (buildLazyMap): the stock catalogue rows are the input and the
// ACTIVE assets release's delivered paths are `supplied`. force=1 and delivered
// rows get no marker; every other force=0 row keeps one. A row whose file is
// recovered under recovered_res_path carries that file's md5 and size and is
// added to the code release's res sidecar, so /res serves it at that md5
// (OA-8, OA-9). An extra-catalogue row the ACTIVE assets release already
// delivered is force=1; every other extra keeps the force=0 marker.
//
// A recovered row the assets release did not deliver whose path is in
// silentShippedExtensions or under silentShippedPathPrefixes travels in the
// silent package itself as a force=1 row with no marker, because its client
// loader never calls AssetDownload (LQ-30, OTA_SILENT_CSB_V1 amendment A1).
//
// A catalogue path the ACTIVE assets release delivered whose recovered bytes
// differ from the delivered md5 also travels inside the silent package, at the
// client's first search path res/web/<rest> whatever its extension: the device
// already holds the delivered file, so AssetDownload never fetches it again and
// only the package overwrite reaches it (OTA_SILENT_STOCK_REPLACE_V1,
// OTA_SILENT_CSB_V1 amendment A3). Its row is force=1 with the recovered md5
// and size and no marker. A delivered path with equal bytes, or no recovered
// file, is left as delivered.
//
// Every directly shipped file also gets a /res sidecar row at its recovered
// relative path, md5 and size, the same row a lazily served recovered file
// gets, so a device that still holds a lazy marker for it downloads the shipped
// bytes, the preload completes and the marker is cleared instead of retrying a
// 404 forever (OTA_SILENT_CSB_V1 amendment A1.1).
//
// All directly shipped bytes must stay under 10% of the active assets release's
// bytes, and the report counts the replacement paths beside the shipped ones so
// an operator sees which delivered files a code release overwrites.
// LazyRecovered counts only the recovered rows still served lazily.
//
// The same recovered rows are returned as a catalogue document: the client
// builds every load-on-demand URL from version.json (AssetDownload.getDownloadInfo_,
// basename.md5) and verifies the download against it, so a recovered file whose
// bytes differ from the stock catalogue can only be fetched once the client's
// version.json carries its md5 and size. A shipped src_32/src_64 version.json is
// promoted to the client's own catalogue at the next boot
// (UpdateScene_64.lua:424-462), which is the silent-patch route for it.
func lazyRefreshPackage(recoveredResPath, sidecarPath string, catalogBaseline stockBaseline, version string) ([]byte, []byte, []resSidecarEntry, []packageEntry, Report, error) {
	report := Report{Lane: string(otarelease.LaneCode), Version: version, MissingSample: []string{}, MismatchSample: []string{}}
	rows, err := readCatalog(catalogBaseline)
	if err != nil {
		return nil, nil, nil, nil, report, err
	}
	root, err := resolveRecoveredResRoot(recoveredResPath)
	if err != nil {
		return nil, nil, nil, nil, report, err
	}
	deliveredEntries, err := readResourceSidecar(sidecarPath)
	if err != nil {
		return nil, nil, nil, nil, report, err
	}
	delivered, err := deliveredCataloguePaths(deliveredEntries)
	if err != nil {
		return nil, nil, nil, nil, report, err
	}
	if len(delivered) == 0 {
		return nil, nil, nil, nil, report, fmt.Errorf("%w: the active assets release delivered no file", ErrNoExactAssets)
	}
	supplied := make(map[string]struct{}, len(delivered))
	for catalogPath := range delivered {
		supplied[catalogPath] = struct{}{}
	}
	rows, sidecar, shipped, recovered, replaced, err := recoveredLazyRows(rows, delivered, root)
	if err != nil {
		return nil, nil, nil, nil, report, err
	}
	extras, err := readExtraCatalogue(root)
	if err != nil {
		return nil, nil, nil, nil, report, err
	}
	var extraShipped []packageEntry
	var extraReplaced []string
	rows, sidecar, extraShipped, extraReplaced, err = appendExtraRows(rows, sidecar, extras, delivered, root)
	if err != nil {
		return nil, nil, nil, nil, report, err
	}
	shipped = append(shipped, extraShipped...)
	replaced = append(replaced, extraReplaced...)
	assetsBytes := int64(0)
	for _, entry := range deliveredEntries {
		assetsBytes += entry.Size
	}
	shippedBytes := int64(0)
	shippedPaths := make([]string, 0, len(shipped))
	for _, entry := range shipped {
		shippedBytes += entry.size
		shippedPaths = append(shippedPaths, entry.path)
	}
	if shippedBytes*10 > assetsBytes {
		return nil, nil, nil, nil, report, fmt.Errorf("%w: the silent release would ship %d bytes, over 10%% of the active assets release's %d", ErrCatalogInvalid, shippedBytes, assetsBytes)
	}
	lazyMap, summary, err := buildLazyMap(rows, supplied)
	if err != nil {
		return nil, nil, nil, nil, report, err
	}
	if err := checkDeliveredUnmarked(lazyMap, supplied); err != nil {
		return nil, nil, nil, nil, report, err
	}
	if len(lazyMap) == 0 {
		return nil, nil, nil, nil, report, fmt.Errorf("%w: the lazy refresh would ship no marker", ErrCatalogInvalid)
	}
	report.LazyConsidered = summary.considered
	report.LazySupplied = summary.supplied
	report.LazyRetained = summary.retained
	report.LazyRecovered = recovered
	report.Shipped = len(shipped)
	report.ShippedBytes = shippedBytes
	report.ShippedSample = sample(shippedPaths)
	report.Replaced = len(replaced)
	report.ReplacedSample = sample(replaced)
	lazyBytes, err := marshalLazyFile(lazyMap)
	if err != nil {
		return nil, nil, nil, nil, report, err
	}
	catalogBytes, err := marshalCatalog(rows)
	if err != nil {
		return nil, nil, nil, nil, report, err
	}
	sort.Slice(sidecar, func(left, right int) bool { return sidecar[left].Path < sidecar[right].Path })
	return lazyBytes, catalogBytes, sidecar, shipped, report, nil
}

// marshalCatalog serialises the refreshed rows in the stock file's shape so the
// client can read it as its own catalogue.
func marshalCatalog(rows []catalogRow) ([]byte, error) {
	encoded, err := marshalNoEscape(rows)
	if err != nil {
		return nil, err
	}
	return append(encoded, '\n'), nil
}

// deliveredCataloguePaths maps the assets release's res-index paths to the
// catalogue paths buildLazyMap compares against, carrying the delivered md5 so a
// recovered file with different bytes can be told apart (OTA_SILENT_STOCK_REPLACE_V1).
func deliveredCataloguePaths(entries []resSidecarEntry) (map[string]string, error) {
	delivered := make(map[string]string, len(entries))
	for _, entry := range entries {
		resourcePath := normalizeCatalogPath(entry.Path)
		if !validCatalogPath(resourcePath) || !validMD5(strings.ToLower(entry.MD5)) {
			return nil, fmt.Errorf("%w: asset sidecar row %q", ErrCatalogInvalid, entry.Path)
		}
		delivered[cataloguePathFromResource(resourcePath)] = strings.ToLower(entry.MD5)
	}
	return delivered, nil
}

// resolveRecoveredResRoot resolves the optional recovery folder; empty means the
// build has no recovered files, a set but unusable folder is refused (OA-9).
func resolveRecoveredResRoot(recoveredResPath string) (resRoot, error) {
	if recoveredResPath == "" {
		return resRoot{}, nil
	}
	root, err := resolveResRoot(recoveredResPath)
	if err != nil {
		return resRoot{}, fmt.Errorf("%w: %v", ErrRecoveredResPathMissing, err)
	}
	return root, nil
}

// recoveredLazyRows replaces a marker row's catalogue md5 and size with the
// file found under recovered_res_path. A found row in silentShippedExtensions or
// under silentShippedPathPrefixes is force=1 with a package entry and a sidecar
// row at the same relative path and md5; every other found row stays lazy with a
// sidecar row, and an unrecovered row keeps its catalogue row and points at the
// path the recovery lane will supply (res/web/... -> web/...).
//
// A path the ACTIVE assets release delivered whose recovered bytes differ from
// the delivered md5 becomes force=1 at the recovered md5 and size with a package
// entry at res/web/<rest> and a sidecar row, whatever the row's own force and the
// extension, and its path is returned in replaced; the delivered file is on the
// device already, so only the package overwrite reaches it
// (OTA_SILENT_STOCK_REPLACE_V1, OTA_SILENT_CSB_V1 amendment A3). A delivered
// path with equal bytes, or no recovered file, stays as delivered.
func recoveredLazyRows(rows []catalogRow, delivered map[string]string, root resRoot) ([]catalogRow, []resSidecarEntry, []packageEntry, int, []string, error) {
	adjusted := make([]catalogRow, len(rows))
	copy(adjusted, rows)
	sidecar := make([]resSidecarEntry, 0, len(rows))
	shipped := make([]packageEntry, 0)
	replaced := make([]string, 0)
	recovered := 0
	for index := range adjusted {
		row := &adjusted[index]
		catalogPath := normalizeCatalogPath(row.Path)
		if catalogPath == "" {
			continue
		}
		if deliveredMD5, isDelivered := delivered[catalogPath]; isDelivered {
			relative, size, md5Text, found, err := recoveredFile(root, catalogPath)
			if err != nil {
				return nil, nil, nil, 0, nil, err
			}
			if !found || md5Text == deliveredMD5 {
				continue
			}
			entry, err := shippedPackageEntry(catalogPath, relative, size, md5Text, root)
			if err != nil {
				return nil, nil, nil, 0, nil, err
			}
			row.MD5 = md5Text
			row.Size = size
			row.Force = 1
			shipped = append(shipped, entry)
			sidecar = append(sidecar, resSidecarEntry{Path: relative, MD5: md5Text, Size: size})
			replaced = append(replaced, catalogPath)
			continue
		}
		if row.Force == 1 {
			continue
		}
		relative, size, md5Text, found, err := recoveredFile(root, catalogPath)
		if err != nil {
			return nil, nil, nil, 0, nil, err
		}
		if !found {
			sidecar = append(sidecar, resSidecarEntry{Path: strings.TrimPrefix(catalogPath, "res/"), MD5: strings.ToLower(row.MD5), Size: row.Size})
			continue
		}
		row.MD5 = md5Text
		row.Size = size
		if shippedInSilentRelease(catalogPath) {
			entry, err := shippedPackageEntry(catalogPath, relative, size, md5Text, root)
			if err != nil {
				return nil, nil, nil, 0, nil, err
			}
			row.Force = 1
			shipped = append(shipped, entry)
			sidecar = append(sidecar, resSidecarEntry{Path: relative, MD5: md5Text, Size: size})
			continue
		}
		recovered++
		sidecar = append(sidecar, resSidecarEntry{Path: relative, MD5: md5Text, Size: size})
	}
	return adjusted, sidecar, shipped, recovered, replaced, nil
}

// shippedPackageEntry is one recovered file the silent package carries at the
// client's first search path, res/web/<rest>, so it replaces a stale lazy copy.
func shippedPackageEntry(catalogPath, relative string, size int64, md5Text string, root resRoot) (packageEntry, error) {
	archiveName, err := silentArchiveName(catalogPath)
	if err != nil {
		return packageEntry{}, err
	}
	return packageEntry{
		path:   archiveName,
		source: filepath.Join(root.lexical, filepath.FromSlash(relative)),
		size:   size,
		md5:    md5Text,
	}, nil
}

// checkDeliveredUnmarked fails closed when the map and delivered set overlap.
func checkDeliveredUnmarked(lazyMap map[string]string, supplied map[string]struct{}) error {
	for catalogPath := range supplied {
		key, err := lazyKey(catalogPath)
		if err != nil {
			continue
		}
		if _, marked := lazyMap[key]; marked {
			return fmt.Errorf("%w: the delivered path %q kept a lazy marker", ErrCatalogInvalid, catalogPath)
		}
	}
	return nil
}

func readResourceSidecar(path string) ([]resSidecarEntry, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("%w: the active assets sidecar is missing: %v", ErrNoExactAssets, err)
		}
		return nil, fmt.Errorf("%w: active assets sidecar: %v", ErrBuildIO, err)
	}
	var document resSidecarDocument
	if err := json.Unmarshal(content, &document); err != nil {
		return nil, fmt.Errorf("%w: active assets sidecar: %v", ErrCatalogInvalid, err)
	}
	return document.Entries, nil
}

// recoveredFile finds the current file for a catalogue row through the same
// candidate forms the assets lane collects, and returns its path relative to
// recovered_res_path plus its current size and md5.
func recoveredFile(root resRoot, catalogPath string) (string, int64, string, bool, error) {
	if root.lexical == "" {
		return "", 0, "", false, nil
	}
	for _, candidate := range assetCandidates(root.lexical, catalogPath) {
		info, err := os.Stat(candidate)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		resolved, ok := withinResRoot(root, candidate)
		if !ok {
			continue
		}
		size, md5Text, err := digestFile(resolved)
		if err != nil {
			return "", 0, "", false, err
		}
		relative, err := filepath.Rel(root.lexical, candidate)
		if err != nil {
			return "", 0, "", false, fmt.Errorf("%w: asset path: %v", ErrBuildIO, err)
		}
		return filepath.ToSlash(relative), size, md5Text, true, nil
	}
	return "", 0, "", false, nil
}

// cataloguePathFromResource maps a res_path-relative candidate back to the
// client lazy path (res/web/...).
func cataloguePathFromResource(resourcePath string) string {
	switch {
	case strings.HasPrefix(resourcePath, "res/web/"):
		return resourcePath
	case strings.HasPrefix(resourcePath, "web/"):
		return "res/" + resourcePath
	case strings.HasPrefix(resourcePath, "res/"):
		return "res/web/" + strings.TrimPrefix(resourcePath, "res/")
	default:
		return "res/web/" + resourcePath
	}
}

func digestFile(path string) (int64, string, error) {
	file, err := os.Open(path)
	if err != nil {
		return 0, "", fmt.Errorf("%w: %v", ErrBuildIO, err)
	}
	defer file.Close()
	digest := md5.New()
	size, err := io.Copy(digest, file)
	if err != nil {
		return 0, "", fmt.Errorf("%w: %v", ErrBuildIO, err)
	}
	return size, hex.EncodeToString(digest.Sum(nil)), nil
}
