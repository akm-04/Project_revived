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

// lazyRefreshPackage rebuilds the code lane's lazyFile.json and version.json
// from the merged serving view: the stock catalogue, the ACTIVE assets
// release's delivered rows and the code release's recovered rows, with the
// newest release winning per path (the same rule as Serving.mergeSidecarEntries).
// A path the assets release delivered keeps that release's md5 and size in the
// shipped catalogue even when it differs from the stock catalogue, and gets a
// lazy marker at the delivered md5, so a code release never hides an
// assets-lane file behind a stock md5 no root has.
//
// The stock catalogue rows are the input; a delivered row the assets release
// serves wins over the stock row, and a recovered file wins over both. force=1
// rows never get a marker. A delivered row with the same md5 as the stock row
// gets no marker; a delivered row with another md5 gets one at the delivered
// md5 and size. Every other force=0 row keeps a marker at its recovered md5
// (with a code-release /res sidecar row) or at the stock md5 until the asset
// lane recovers it (OA-8). A recovered row the assets release did not deliver
// whose path is in silentShippedExtensions or under silentShippedPathPrefixes
// travels in the silent package itself as a force=1 row with no marker,
// because its client loader never calls AssetDownload (LQ-30,
// OTA_SILENT_CSB_V1 amendment A1).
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
// The code release's res sidecar carries a row only for a file it can serve
// from recovered_res_path at that row's md5. An unrecovered catalogue row keeps
// its lazy marker (OA-8) but never a sidecar row, so it cannot shadow a
// servable assets row (newest release wins); the build reports every such
// dropped row in Report.SidecarDropped with its first paths.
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
func lazyRefreshPackage(recoveredResPath, assetsResPath, sidecarPath string, catalogBaseline stockBaseline, version string) ([]byte, []byte, []resSidecarEntry, []packageEntry, Report, error) {
	report := Report{Lane: string(otarelease.LaneCode), Version: version, MissingSample: []string{}, MismatchSample: []string{}, SidecarDroppedSample: []string{}}
	rows, err := readCatalog(catalogBaseline)
	if err != nil {
		return nil, nil, nil, nil, report, err
	}
	stockMD5 := catalogueMD5s(rows)
	root, err := resolveRecoveredResRoot(recoveredResPath)
	if err != nil {
		return nil, nil, nil, nil, report, err
	}
	assetsRoot, err := resolveAssetsResRoot(assetsResPath)
	if err != nil {
		return nil, nil, nil, nil, report, err
	}
	deliveredEntries, err := readResourceSidecar(sidecarPath)
	if err != nil {
		return nil, nil, nil, nil, report, err
	}
	delivered, err := deliveredCatalogueRows(deliveredEntries)
	if err != nil {
		return nil, nil, nil, nil, report, err
	}
	if len(delivered) == 0 {
		return nil, nil, nil, nil, report, fmt.Errorf("%w: the active assets release delivered no file", ErrNoExactAssets)
	}
	usable, droppedAssets, err := verifiedDeliveredRows(delivered, assetsRoot)
	if err != nil {
		return nil, nil, nil, nil, report, err
	}
	dropped := append([]string{}, droppedAssets...)
	rows, sidecar, shipped, recovered, replaced, err := mergedCatalogueRows(rows, usable, root)
	if err != nil {
		return nil, nil, nil, nil, report, err
	}
	extras, err := readExtraCatalogue(root)
	if err != nil {
		return nil, nil, nil, nil, report, err
	}
	var extraShipped []packageEntry
	var extraReplaced []string
	rows, sidecar, extraShipped, extraReplaced, err = appendExtraRows(rows, sidecar, extras, deliveredMD5s(usable), root)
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
	codeRows := sidecarByCatalogue(sidecar)
	lazyMap, summary, unserved, err := buildRefreshedLazyMap(rows, stockMD5, usable, codeRows)
	if err != nil {
		return nil, nil, nil, nil, report, err
	}
	if err := checkRefreshedLazyMap(lazyMap, usable, codeRows); err != nil {
		return nil, nil, nil, nil, report, err
	}
	flagUnserved(rows, unserved)
	dropped = append(dropped, unserved...)
	dropped = uniqueSorted(dropped)
	report.LazyConsidered = summary.considered
	report.LazySupplied = summary.supplied
	report.LazyRetained = summary.retained
	report.LazyOmitted = summary.omitted
	report.LazyRecovered = recovered
	report.Shipped = len(shipped)
	report.ShippedBytes = shippedBytes
	report.ShippedSample = sample(shippedPaths)
	report.Replaced = len(replaced)
	report.ReplacedSample = sample(replaced)
	report.SidecarDropped = len(dropped)
	report.SidecarDroppedSample = sample(dropped)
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

// flagUnserved marks the shipped catalogue rows that got no lazy marker because
// nothing serves them; the device still holds markers seeded from the stock
// catalogue (UpdateScene_64.lua first-boot pass) and only the client reconcile
// can drop those (OA-8 A2).
func flagUnserved(rows []catalogRow, unserved []string) {
	flagged := make(map[string]struct{}, len(unserved))
	for _, path := range unserved {
		flagged[path] = struct{}{}
	}
	for index := range rows {
		if _, found := flagged[normalizeCatalogPath(rows[index].Path)]; found {
			rows[index].Unserved = 1
		}
	}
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

// uniqueSorted removes duplicate report paths and orders the rest, so a row
// refused by two checks (an unverified assets row that is also unrecovered) is
// counted once.
func uniqueSorted(values []string) []string {
	seen := make(map[string]struct{}, len(values))
	unique := make([]string, 0, len(values))
	for _, value := range values {
		if _, duplicate := seen[value]; duplicate {
			continue
		}
		seen[value] = struct{}{}
		unique = append(unique, value)
	}
	sort.Strings(unique)
	return unique
}

// catalogueMD5s indexes the stock catalogue's md5 by normalized path, so the
// lazy builder can tell a delivered row that agrees with the stock catalogue
// from one that replaces it at another md5.
func catalogueMD5s(rows []catalogRow) map[string]string {
	digests := make(map[string]string, len(rows))
	for _, row := range rows {
		catalogPath := normalizeCatalogPath(row.Path)
		if catalogPath == "" {
			continue
		}
		digests[catalogPath] = strings.ToLower(row.MD5)
	}
	return digests
}

// deliveredCatalogueRows maps the assets release's res-index rows to the
// catalogue paths the merge compares against, keeping each row's relative path
// and size so the catalogue and a lazy override carry the served md5 and size
// (OTA_SILENT_STOCK_REPLACE_V1).
func deliveredCatalogueRows(entries []resSidecarEntry) (map[string]resSidecarEntry, error) {
	delivered := make(map[string]resSidecarEntry, len(entries))
	for _, entry := range entries {
		resourcePath := normalizeCatalogPath(entry.Path)
		if !validCatalogPath(resourcePath) || !validMD5(strings.ToLower(entry.MD5)) {
			return nil, fmt.Errorf("%w: asset sidecar row %q", ErrCatalogInvalid, entry.Path)
		}
		entry.Path = resourcePath
		entry.MD5 = strings.ToLower(entry.MD5)
		delivered[cataloguePathFromResource(resourcePath)] = entry
	}
	return delivered, nil
}

func deliveredMD5s(delivered map[string]resSidecarEntry) map[string]string {
	digests := make(map[string]string, len(delivered))
	for catalogPath, entry := range delivered {
		digests[catalogPath] = entry.MD5
	}
	return digests
}

// sidecarByCatalogue indexes the code release's own res rows by the catalogue
// path the lazy builder walks.
func sidecarByCatalogue(entries []resSidecarEntry) map[string]resSidecarEntry {
	rows := make(map[string]resSidecarEntry, len(entries))
	for _, entry := range entries {
		rows[cataloguePathFromResource(normalizeCatalogPath(entry.Path))] = entry
	}
	return rows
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

// resolveAssetsResRoot resolves the optional assets folder a code lazy refresh
// verifies the ACTIVE assets release's rows against. An empty path trusts the
// assets release's sidecar, which its own build verified; a set but unusable
// path is refused rather than silently skipping the check.
func resolveAssetsResRoot(assetsResPath string) (resRoot, error) {
	if assetsResPath == "" {
		return resRoot{}, nil
	}
	root, err := resolveResRoot(assetsResPath)
	if err != nil {
		return resRoot{}, fmt.Errorf("%w: %v", ErrResPathMissing, err)
	}
	return root, nil
}

// verifiedDeliveredRows keeps the assets rows whose file exists under the
// assets res root at the sidecar's md5 and returns the catalogue paths it
// refused. A refused row is not merged into the shipped catalogue and gets no
// override marker, so the code release never advertises bytes the assets root
// cannot serve.
func verifiedDeliveredRows(delivered map[string]resSidecarEntry, root resRoot) (map[string]resSidecarEntry, []string, error) {
	if root.lexical == "" {
		return delivered, nil, nil
	}
	usable := make(map[string]resSidecarEntry, len(delivered))
	dropped := make([]string, 0)
	for catalogPath, entry := range delivered {
		verified, err := verifiedResFile(root, entry.Path, entry.MD5)
		if err != nil {
			return nil, nil, err
		}
		if !verified {
			dropped = append(dropped, catalogPath)
			continue
		}
		usable[catalogPath] = entry
	}
	sort.Strings(dropped)
	return usable, dropped, nil
}

// verifiedResFile reports whether resourcePath resolves inside root to a
// regular file with the expected md5, the same check Serving.openVerified makes
// before it serves an assets row.
func verifiedResFile(root resRoot, resourcePath, expectedMD5 string) (bool, error) {
	candidate := filepath.Join(root.lexical, filepath.FromSlash(resourcePath))
	info, err := os.Stat(candidate)
	if err != nil || !info.Mode().IsRegular() {
		return false, nil
	}
	resolved, ok := withinResRoot(root, candidate)
	if !ok {
		return false, nil
	}
	actual, err := md5File(resolved)
	if err != nil {
		return false, fmt.Errorf("%w: %v", ErrBuildIO, err)
	}
	return actual == expectedMD5, nil
}

// mergedCatalogueRows applies the newest-release-wins rule to the shipped
// catalogue. A delivered row takes the assets release's md5 and size, a
// delivered path whose recovered bytes differ becomes a force=1 silent
// replacement with a package entry and a sidecar row, and an undelivered
// recovered row takes the recovered md5 and size. An unrecovered row keeps its
// stock row and gets no sidecar row, because the code release cannot serve it
// from recovered_res_path; it keeps its lazy marker in buildRefreshedLazyMap
// (OA-8).
func mergedCatalogueRows(rows []catalogRow, delivered map[string]resSidecarEntry, root resRoot) ([]catalogRow, []resSidecarEntry, []packageEntry, int, []string, error) {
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
		if assetsRow, isDelivered := delivered[catalogPath]; isDelivered {
			relative, size, md5Text, found, err := recoveredFile(root, catalogPath)
			if err != nil {
				return nil, nil, nil, 0, nil, err
			}
			if found && md5Text != assetsRow.MD5 {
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
			row.MD5 = assetsRow.MD5
			row.Size = assetsRow.Size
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

// buildRefreshedLazyMap applies OA-8 to the merged rows: a force=1 row never
// gets a marker; a delivered row gets one only when the assets release serves a
// different md5 than the stock catalogue row (the union override); a code-served
// row gets one at its recovered md5; every other force=0 row keeps the stock
// marker so the client retries until the asset lane recovers it. The returned
// paths are the rows with no code sidecar row: the build refuses to advertise a
// file it cannot serve from recovered_res_path.
func buildRefreshedLazyMap(rows []catalogRow, stockMD5 map[string]string, delivered, codeRows map[string]resSidecarEntry) (map[string]string, lazyStateSummary, []string, error) {
	lazyMap := make(map[string]string)
	summary := lazyStateSummary{}
	dropped := make([]string, 0)
	for _, row := range rows {
		if row.Force == 1 {
			continue
		}
		catalogPath := normalizeCatalogPath(row.Path)
		if catalogPath == "" {
			continue
		}
		summary.considered++
		key, err := lazyKey(catalogPath)
		if err != nil {
			return nil, summary, nil, err
		}
		if _, served := codeRows[catalogPath]; served {
			value, err := lazyValue(row)
			if err != nil {
				return nil, summary, nil, err
			}
			lazyMap[key] = value
			summary.retained++
			continue
		}
		if assetsRow, isDelivered := delivered[catalogPath]; isDelivered {
			if stockMD5[catalogPath] == assetsRow.MD5 {
				summary.supplied++
				continue
			}
			value, err := lazyValue(catalogRow{Path: catalogPath, MD5: assetsRow.MD5, Size: assetsRow.Size, Version: row.Version})
			if err != nil {
				return nil, summary, nil, err
			}
			lazyMap[key] = value
			summary.retained++
			continue
		}
		// OA-8 A1: a marker nobody serves 404s forever and hangs the window preload; with no
		// marker the file reads as absent (same blank sprite), and recovery re-adds it next build.
		summary.omitted++
		dropped = append(dropped, catalogPath)
	}
	if summary.supplied+summary.retained+summary.omitted != summary.considered {
		return nil, summary, nil, fmt.Errorf("%w: lazy-state accounting mismatch", ErrCatalogInvalid)
	}
	return lazyMap, summary, dropped, nil
}

// checkRefreshedLazyMap fails closed when a marker names a path/md5 the merged
// serving view does not carry: a code marker must match its code sidecar row, a
// delivered marker must match the assets row, and no marker may name a path
// neither release serves (OA-8 A1).
func checkRefreshedLazyMap(lazyMap map[string]string, delivered, codeRows map[string]resSidecarEntry) error {
	for key, raw := range lazyMap {
		var value lazyValuePayload
		if err := json.Unmarshal([]byte(raw), &value); err != nil {
			return fmt.Errorf("%w: lazy value %q: %v", ErrCatalogInvalid, key, err)
		}
		catalogPath := normalizeCatalogPath(value.Path)
		if codeRow, served := codeRows[catalogPath]; served {
			if value.MD5 != codeRow.MD5 {
				return fmt.Errorf("%w: marker %q does not match its code sidecar row", ErrCatalogInvalid, catalogPath)
			}
			continue
		}
		if assetsRow, isDelivered := delivered[catalogPath]; isDelivered {
			if value.MD5 != assetsRow.MD5 {
				return fmt.Errorf("%w: marker %q does not match the assets row", ErrCatalogInvalid, catalogPath)
			}
			continue
		}
		return fmt.Errorf("%w: marker %q is served by neither the code nor the assets release", ErrCatalogInvalid, catalogPath)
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
