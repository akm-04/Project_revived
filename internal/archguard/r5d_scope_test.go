package archguard

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// lockRecord is the generated system-map lock view of one system.
type lockRecord struct {
	Locks struct {
		Ranks          []string            `json:"ranks"`
		RowLocks       []string            `json:"row_locks"`
		RowLockMethods map[string][]string `json:"row_lock_methods"`
	} `json:"locks"`
	Tables struct {
		Read    []string `json:"read"`
		Written []string `json:"written"`
	} `json:"tables"`
}

// The generator's full row-lock grammar, including KEY SHARE.
var traceLock = regexp.MustCompile(`([a-z_][a-z0-9_]*) FOR (?:NO KEY |KEY )?(?:UPDATE|SHARE)`)

var (
	adventureBoundary = []string{"players", "shared_rooms"}
	illusionBoundary  = []string{"account_sessions", "accounts", "gameplay_contexts", "players", "shared_rooms"}
)

// lockedTables lists the tables a trace takes a row lock on.
func lockedTables(trace string) []string {
	seen := map[string]bool{}
	for _, match := range traceLock.FindAllStringSubmatch(trace, -1) {
		seen[match[1]] = true
	}
	tables := make([]string, 0, len(seen))
	for table := range seen {
		tables = append(tables, table)
	}
	sort.Strings(tables)
	return tables
}

// readTableOwners reads the canonical table ownership contract, which is
// independent of the generated map's per-system lock attribution.
func readTableOwners(t *testing.T) map[string]string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(repoRoot(t), "docs", "architecture", "CANONICAL_TABLE_OWNERSHIP.json"))
	if err != nil {
		t.Fatal(err)
	}
	var document struct {
		Tables map[string]struct {
			Owner string `json:"owner"`
		} `json:"tables"`
	}
	if err = json.Unmarshal(raw, &document); err != nil {
		t.Fatal(err)
	}
	owners := map[string]string{}
	for table, entry := range document.Tables {
		owners[table] = entry.Owner
	}
	return owners
}

// singleResultViolation rejects a SINGLE result path that takes an edge on a
// table the system owns outside its registered set, on a registered shared
// boundary table outside its registered set, or on a table the canonical
// ownership contract does not know. A foreign owner's table that is not a
// registered boundary is outside this guard's scope.
func singleResultViolation(trace string, owners map[string]string, system string, boundary, allowed []string) error {
	for _, table := range lockedTables(trace) {
		owner, known := owners[table]
		if !known {
			return fmt.Errorf("the SINGLE result path takes the unknown canonical %s lock edge", table)
		}
		if owner != system && !slices.Contains(boundary, table) {
			continue
		}
		if !slices.Contains(allowed, table) {
			return fmt.Errorf("the SINGLE result path takes the unregistered %s lock edge", table)
		}
	}
	return nil
}

// cooperativeViolation requires the registered cooperative room/player edges.
func cooperativeViolation(trace string, required []string) error {
	observed := lockedTables(trace)
	for _, table := range required {
		if !slices.Contains(observed, table) {
			return fmt.Errorf("the cooperative path no longer takes the registered %s edge", table)
		}
	}
	return nil
}

// aggregateViolation checks that the map's lock edges are exactly the
// system-owned and registered shared-boundary edges observed on the scoped
// routes, with no new rank and no unknown canonical table.
func aggregateViolation(record lockRecord, owners map[string]string, system string, boundary []string, single, cooperative string) error {
	if len(record.Locks.Ranks) != 0 {
		return fmt.Errorf("a new lock rank appeared: %v", record.Locks.Ranks)
	}
	union := []string{}
	for _, table := range lockedTables(single + "\n" + cooperative) {
		owner, known := owners[table]
		if !known {
			return fmt.Errorf("the scoped routes take the unknown canonical %s lock edge", table)
		}
		if owner == system || slices.Contains(boundary, table) {
			union = append(union, table)
		}
	}
	if !slices.Equal(union, record.Locks.RowLocks) {
		return fmt.Errorf("system map edges %v are not the single plus cooperative edges %v", record.Locks.RowLocks, union)
	}
	return nil
}

// roomWriterRegistry is the complete generated sharedroomstore writer
// population per system. It is data under a completeness test (PROVENANCE
// Law C): every member is checked and any missing, extra or foreign-owned
// member fails.
var roomWriterRegistry = map[string][]int{
	"adventure": {2410, 2411, 2412, 2413, 2417, 2418, 2420, 2423, 2424, 2425, 2426, 2427, 2428, 2429, 2430, 2431},
	"frienddm":  {515},
	"illusion":  {1349, 1351, 1352, 1353, 1354, 1356, 1357, 1358, 1360, 1363},
	"occult":    {2362, 2363, 2366, 2367, 2368, 2369, 2370, 2371, 2372, 2373, 2374, 2375, 2376, 2377, 2378, 2379, 2380, 2383, 2384},
}

// roomWriterPopulationViolation compares every system's generated
// sharedroomstore writer population with the registered complete set.
func roomWriterPopulationViolation(classes map[int]midClass, registered map[string][]int) error {
	observed := map[string][]int{}
	for mid, class := range classes {
		if writesRoom(class) {
			observed[class.System] = append(observed[class.System], mid)
		}
	}
	for system := range observed {
		slices.Sort(observed[system])
	}
	for system, expected := range registered {
		if !slices.Equal(observed[system], expected) {
			return fmt.Errorf("%s shared-room writer population is %v, want %v", system, observed[system], expected)
		}
	}
	for system, population := range observed {
		if _, known := registered[system]; !known {
			return fmt.Errorf("unregistered %s shared-room writer population %v", system, population)
		}
	}
	return nil
}

func writesRoom(class midClass) bool {
	for _, write := range class.StateWrites {
		if strings.HasPrefix(write, "internal/adapters/postgres/sharedroomstore/store.go:") {
			return true
		}
	}
	return false
}

func readLockRecord(t *testing.T, system string) lockRecord {
	t.Helper()
	path := filepath.Join(repoRoot(t), "docs", "architecture", "system_map", "systems", system+".json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var record lockRecord
	if err = json.Unmarshal(raw, &record); err != nil {
		t.Fatal(err)
	}
	return record
}

// routeTrace pins the registered handler anchor and the exact known static
// callback limits of one verified route. Line numbers are normalized away.
type routeTrace struct {
	system      string
	handler     string
	handlerLine int
	unresolved  []string
	fanouts     []string
}

var routeTraces = map[int]routeTrace{
	2422: {
		system: "adventure", handler: "internal/adapters/stockruntime/adventure_dispatcher.go", handlerLine: 67,
		unresolved: []string{
			"acqCancel@internal/foundation/tx/runner.go",
			"apply@internal/application/adventure/service.go",
			"body@internal/application/generation/transaction.go",
			"body@internal/foundation/tx/runner.go",
			"cancel@internal/foundation/tx/runner.go",
			"load@internal/adapters/postgres/contentstore/mode_catalog.go",
			"reconcileCancel@internal/foundation/tx/runner.go",
			"release@internal/foundation/tx/runner.go",
			"txCancel@internal/foundation/tx/runner.go",
		},
		fanouts: []string{
			"InitFreshHeroTx#9@internal/application/characterhero/facet_chain.go",
			"InitFreshHeroTx#9@internal/application/characterhero/fresh_facets.go",
			"Resolve#21@internal/foundation/tx/runner.go",
		},
	},
	2423: {
		system: "adventure", handler: "internal/adapters/stockruntime/adventure_dispatcher.go", handlerLine: 67,
		unresolved: []string{
			"acqCancel@internal/foundation/tx/runner.go",
			"apply@internal/application/adventure/service.go",
			"body@internal/application/generation/transaction.go",
			"body@internal/foundation/tx/runner.go",
			"cancel@internal/foundation/tx/runner.go",
			"liveDef@internal/application/characterasset/appearance_projection.go",
			"load@internal/adapters/postgres/contentstore/mode_catalog.go",
			"reconcileCancel@internal/foundation/tx/runner.go",
			"release@internal/foundation/tx/runner.go",
			"skinDef@internal/application/characterasset/appearance_projection.go",
			"txCancel@internal/foundation/tx/runner.go",
		},
		fanouts: []string{
			"InitFreshHeroTx#9@internal/application/characterhero/facet_chain.go",
			"InitFreshHeroTx#9@internal/application/characterhero/fresh_facets.go",
			"OverlayMID1#29@internal/application/adventure/coop.go",
			"OverlayMID1#29@internal/application/adventure/coop.go",
			"OverlayMID1#29@internal/application/heroforce/best.go",
			"Resolve#21@internal/foundation/tx/runner.go",
		},
	},
	1347: {
		system: "illusion", handler: "internal/adapters/stockruntime/illusion_dispatcher.go", handlerLine: 38,
		unresolved: []string{
			"acqCancel@internal/foundation/tx/runner.go",
			"apply@internal/application/illusion/service.go",
			"body@internal/application/generation/transaction.go",
			"body@internal/foundation/tx/runner.go",
			"cancel@internal/foundation/tx/runner.go",
			"load@internal/adapters/postgres/contentstore/mode_catalog.go",
			"reconcileCancel@internal/foundation/tx/runner.go",
			"release@internal/foundation/tx/runner.go",
			"txCancel@internal/foundation/tx/runner.go",
		},
		fanouts: []string{"Resolve#21@internal/foundation/tx/runner.go"},
	},
	1358: {
		system: "illusion", handler: "internal/adapters/stockruntime/illusion_room_dispatcher.go", handlerLine: 50,
		unresolved: []string{
			"acqCancel@internal/foundation/tx/runner.go",
			"body@internal/application/generation/transaction.go",
			"body@internal/foundation/tx/runner.go",
			"build@internal/application/combat/service.go",
			"cancel@internal/foundation/tx/runner.go",
			"liveDef@internal/application/characterasset/appearance_projection.go",
			"load@internal/adapters/postgres/contentstore/mode_catalog.go",
			"reconcileCancel@internal/foundation/tx/runner.go",
			"release@internal/foundation/tx/runner.go",
			"skinDef@internal/application/characterasset/appearance_projection.go",
			"styleDef@internal/application/characterasset/appearance_projection.go",
			"txCancel@internal/foundation/tx/runner.go",
		},
		fanouts: []string{
			"OverlayMID1#29@internal/application/combat/freeze.go",
			"OverlayMID1#29@internal/application/combat/freeze.go",
			"OverlayMID1#29@internal/application/illusion/team.go",
			"OverlayMID1#29@internal/application/illusion/team.go",
			"Resolve#21@internal/foundation/tx/runner.go",
			"Validate#136@internal/adapters/postgres/librarystore/facets.go",
		},
	},
}

var traceFanout = regexp.MustCompile(`^FANOUT (\S+) has ([0-9]+) implementers, not followed: .+ at ([^: ]+):[0-9]+$`)

func fanoutEdges(output string) []string {
	edges := []string{}
	for _, line := range strings.Split(output, "\n") {
		marker := strings.TrimSpace(line)
		if !strings.HasPrefix(marker, "FANOUT ") {
			continue
		}
		match := traceFanout.FindStringSubmatch(marker)
		if match == nil {
			edges = append(edges, marker)
			continue
		}
		edges = append(edges, match[1]+"#"+match[2]+"@"+match[3])
	}
	sort.Strings(edges)
	return edges
}

// unresolvedEdges normalizes each unresolved callback to symbol@source-path.
func unresolvedEdges(output string) []string {
	found := map[string]bool{}
	for _, line := range strings.Split(output, "\n") {
		rest, marked := strings.CutPrefix(strings.TrimSpace(line), "UNRESOLVED ")
		if !marked {
			continue
		}
		fields := strings.Fields(rest)
		if len(fields) >= 3 && fields[1] == "at" {
			path := fields[2]
			if colon := strings.LastIndexByte(path, ':'); colon > 0 {
				path = path[:colon]
			}
			found[fields[0]+"@"+path] = true
			continue
		}
		found[rest] = true
	}
	edges := make([]string, 0, len(found))
	for edge := range found {
		edges = append(edges, edge)
	}
	sort.Strings(edges)
	return edges
}

// traceShapeViolation rejects a trace with the wrong registered anchor, a
// truncated call graph, a skipped registered wrapper, or any unresolved
// callback outside the exact known limits of the verified route.
func traceShapeViolation(mid int, output string, expectation routeTrace) error {
	lines := strings.Split(output, "\n")
	header := lines[0]
	if !strings.HasPrefix(header, fmt.Sprintf("MID %d handler ", mid)) {
		return fmt.Errorf("trace %d has no registered handler header: %q", mid, header)
	}
	anchor := fmt.Sprintf("%s:%d", expectation.handler, expectation.handlerLine)
	if !strings.HasSuffix(header, anchor) {
		return fmt.Errorf("trace %d root is %q, want handler %s", mid, header, anchor)
	}
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "BOUND ") {
			return fmt.Errorf("trace %d is truncated: %s", mid, trimmed)
		}
		if strings.Contains(trimmed, "UNRESOLVED registered wrapper") {
			return fmt.Errorf("trace %d omits a registered wrapper: %s", mid, trimmed)
		}
	}
	if observed := unresolvedEdges(output); !slices.Equal(observed, expectation.unresolved) {
		return fmt.Errorf("trace %d unresolved callbacks changed: got %v, want %v", mid, observed, expectation.unresolved)
	}
	if observed := fanoutEdges(output); !slices.Equal(observed, expectation.fanouts) {
		return fmt.Errorf("trace %d fanout callbacks changed: got %v, want %v", mid, observed, expectation.fanouts)
	}
	return nil
}

// registeredHandler is the system map's own MID entry anchor.
func registeredHandler(t *testing.T, system string, mid int) (string, int) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(repoRoot(t), "docs", "architecture", "system_map", "systems", system+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var record struct {
		MIDs []struct {
			MID     int `json:"mid"`
			Handler struct {
				File string `json:"file"`
				Line int    `json:"line"`
			} `json:"handler"`
		} `json:"mids"`
	}
	if err = json.Unmarshal(raw, &record); err != nil {
		t.Fatal(err)
	}
	for _, entry := range record.MIDs {
		if entry.MID == mid {
			return entry.Handler.File, entry.Handler.Line
		}
	}
	t.Fatalf("%s system map has no MID %d entry", system, mid)
	return "", 0
}

// traceMID runs the system map's own registered-MID trace for one MID and
// checks it is the registered route, complete, and within its known limits.
func traceMID(t *testing.T, mid int) string {
	t.Helper()
	expectation, known := routeTraces[mid]
	if !known {
		t.Fatalf("no registered trace expectation for MID %d", mid)
	}
	handler, line := registeredHandler(t, expectation.system, mid)
	if handler != expectation.handler || line != expectation.handlerLine {
		t.Fatalf("MID %d handler anchor is %s:%d, want %s:%d", mid, handler, line, expectation.handler, expectation.handlerLine)
	}
	classes := readMIDClasses(t)
	class, found := classes[mid]
	if !found {
		t.Fatalf("MID_CLASSES.json has no row for MID %d", mid)
	}
	if class.System != expectation.system {
		t.Fatalf("MID %d is classified %q, want %q", mid, class.System, expectation.system)
	}
	command := exec.Command("go", "run", "./tools/system_map_mids", "--trace", strconv.Itoa(mid))
	command.Dir = repoRoot(t)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("trace MID %d: %v\n%s", mid, err, output)
	}
	if err = traceShapeViolation(mid, string(output), expectation); err != nil {
		t.Fatal(err)
	}
	return string(output)
}

// midClass is the generated per-MID source evidence used to scope the guards.
type midClass struct {
	MID         int      `json:"mid"`
	System      string   `json:"system"`
	StateWrites []string `json:"state_writes"`
}

func readMIDClasses(t *testing.T) map[int]midClass {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(repoRoot(t), "docs", "architecture", "system_map", "MID_CLASSES.json"))
	if err != nil {
		t.Fatal(err)
	}
	var document struct {
		MIDs []midClass `json:"mids"`
	}
	if err = json.Unmarshal(raw, &document); err != nil {
		t.Fatal(err)
	}
	classes := map[int]midClass{}
	for _, class := range document.MIDs {
		classes[class.MID] = class
	}
	return classes
}

func syntheticTrace(mid int, expectation routeTrace, extra ...string) string {
	lines := []string{fmt.Sprintf("MID %d handler stockruntime.Dispatcher %s:%d", mid, expectation.handler, expectation.handlerLine)}
	for _, edge := range expectation.unresolved {
		symbol, path, _ := strings.Cut(edge, "@")
		lines = append(lines, fmt.Sprintf("  UNRESOLVED %s at %s:1", symbol, path))
	}
	for _, edge := range expectation.fanouts {
		nameCount, path, _ := strings.Cut(edge, "@")
		symbol, count, _ := strings.Cut(nameCount, "#")
		lines = append(lines, fmt.Sprintf("FANOUT %s has %s implementers, not followed: omitted at %s:1", symbol, count, path))
	}
	lines = append(lines, extra...)
	return strings.Join(lines, "\n") + "\n"
}

func TestR5DTraceEvidenceRejectsNewUncertainty(t *testing.T) {
	expectation := routeTraces[2422]
	if err := traceShapeViolation(2422, syntheticTrace(2422, expectation), expectation); err != nil {
		t.Fatalf("the known trace limits were rejected: %v", err)
	}
	cases := []struct {
		name   string
		output string
		want   string
	}{
		{"truncated", syntheticTrace(2422, expectation, "  BOUND stopped after 2000 functions"), "truncated"},
		{"registered wrapper", syntheticTrace(2422, expectation, "UNRESOLVED registered wrapper Service.Fight at internal/x.go:1; inner-dispatcher trace omits wrapper effects"), "registered wrapper"},
		{"new unresolved callback", syntheticTrace(2422, expectation, "  UNRESOLVED newCallback at internal/application/new/file.go:9"), "unresolved callbacks"},
		{"missing known callback", syntheticTrace(2422, routeTrace{system: expectation.system, handler: expectation.handler, handlerLine: expectation.handlerLine, unresolved: expectation.unresolved[1:]}), "unresolved callbacks"},
		{"no header", "some other output\n", "handler header"},
		{"wrong root", "MID 2422 handler stockruntime.AdventureDispatcher internal/application/adventure/service.go:67\n", "root"},
	}
	for _, test := range cases {
		err := traceShapeViolation(2422, test.output, expectation)
		if err == nil || !strings.Contains(err.Error(), test.want) {
			t.Fatalf("%s: got %v, want an error containing %q", test.name, err, test.want)
		}
	}
}

func TestR5DTraceEvidenceRejectsChangedFanout(t *testing.T) {
	expectation := routeTraces[2422]
	known := syntheticTrace(2422, expectation)
	resolve := "FANOUT Resolve has 21 implementers, not followed: omitted at internal/foundation/tx/runner.go:1\n"
	cases := map[string]string{
		"new marker":       known + "FANOUT NewEffect has 4 implementers, not followed: omitted at internal/application/adventure/new.go:1\n",
		"missing marker":   strings.Replace(known, resolve, "", 1),
		"changed count":    strings.Replace(known, resolve, strings.Replace(resolve, "has 21", "has 22", 1), 1),
		"changed callsite": strings.Replace(known, resolve, strings.Replace(resolve, "tx/runner.go", "tx/other.go", 1), 1),
		"repeated marker":  known + resolve,
		"malformed marker": known + "FANOUT unknown marker\n",
	}
	for name, output := range cases {
		if err := traceShapeViolation(2422, output, expectation); err == nil {
			t.Fatalf("%s fanout was accepted", name)
		}
	}
}

func TestR5DSingleResultLockScopeRejectsNewEdge(t *testing.T) {
	owners := readTableOwners(t)
	adventure := readLockRecord(t, "adventure")
	if _, registered := adventure.Locks.RowLockMethods["adventure_attempt_settlements"]; registered {
		t.Fatal("this negative assumes the generated map does not attribute the owned attempt table")
	}
	illusionSingle := []string{"account_sessions", "accounts", "gameplay_contexts", "illusion_occurrence_results", "illusion_occurrences", "illusion_players", "players"}
	rejections := []struct {
		name  string
		trace string
	}{
		{"adventure player edge", "lock players FOR UPDATE"},
		{"adventure room edge", "lock shared_rooms FOR UPDATE"},
		{"owned table absent from the generated map", "lock adventure_attempt_settlements FOR UPDATE"},
		{"unknown canonical table", "lock not_a_canonical_table FOR UPDATE"},
		{"key share edge", "lock players FOR KEY SHARE"},
	}
	for _, rejection := range rejections {
		if err := singleResultViolation(rejection.trace, owners, "adventure", adventureBoundary, nil); err == nil {
			t.Fatalf("an adventure single result %s was accepted", rejection.name)
		}
	}
	if err := singleResultViolation("lock shared_rooms FOR UPDATE", owners, "illusion", illusionBoundary, illusionSingle); err == nil {
		t.Fatal("an illusion single result room lock was accepted")
	}
	if err := singleResultViolation("lock players FOR NO KEY UPDATE", owners, "illusion", illusionBoundary, illusionSingle); err != nil {
		t.Fatalf("the registered illusion player edge was rejected: %v", err)
	}
	if err := singleResultViolation("lock combat_attempts FOR UPDATE", owners, "adventure", adventureBoundary, nil); err != nil {
		t.Fatalf("a known foreign-owner edge outside the boundary was rejected: %v", err)
	}
	if err := cooperativeViolation("lock players FOR UPDATE\nlock shared_rooms FOR UPDATE", adventureBoundary); err != nil {
		t.Fatalf("the registered cooperative edges were rejected: %v", err)
	}
	if err := cooperativeViolation("lock shared_rooms FOR UPDATE", adventureBoundary); err == nil {
		t.Fatal("a cooperative path missing the player edge was accepted")
	}
	ranked := lockRecord{}
	ranked.Locks.Ranks = []string{"AttemptLockRank"}
	if err := aggregateViolation(ranked, owners, "adventure", adventureBoundary, "", ""); err == nil {
		t.Fatal("a new lock rank was accepted")
	}
	synthetic := lockRecord{}
	synthetic.Locks.RowLocks = []string{"players"}
	if err := aggregateViolation(synthetic, owners, "adventure", adventureBoundary, "lock players FOR UPDATE\nlock shared_rooms FOR UPDATE", ""); err == nil {
		t.Fatal("an aggregate missing a scoped edge was accepted")
	}
	if err := aggregateViolation(synthetic, owners, "adventure", adventureBoundary, "lock not_a_canonical_table FOR UPDATE", ""); err == nil {
		t.Fatal("an aggregate trace with an unknown canonical table was accepted")
	}
}

func TestR5DCooperativeWriterPopulationsAreRegistered(t *testing.T) {
	if err := roomWriterPopulationViolation(readMIDClasses(t), roomWriterRegistry); err != nil {
		t.Fatal(err)
	}
	classes := readMIDClasses(t)
	cases := []struct {
		name    string
		classes map[int]midClass
	}{
		{"extra adventure writer", withMIDClass(classes, midClass{MID: 9999, System: "adventure", StateWrites: []string{"internal/adapters/postgres/sharedroomstore/store.go:93"}})},
		{"foreign-owned writer", withMIDClass(classes, midClass{MID: 9999, System: "otherevent", StateWrites: []string{"internal/adapters/postgres/sharedroomstore/store.go:93"}})},
		{"missing cooperative writer", withoutMID(classes, 2423)},
	}
	for _, test := range cases {
		if err := roomWriterPopulationViolation(test.classes, roomWriterRegistry); err == nil {
			t.Fatalf("%s was accepted", test.name)
		}
	}
}

func withMIDClass(classes map[int]midClass, extra midClass) map[int]midClass {
	copied := map[int]midClass{}
	for mid, class := range classes {
		copied[mid] = class
	}
	copied[extra.MID] = extra
	return copied
}

func withoutMID(classes map[int]midClass, removed int) map[int]midClass {
	copied := map[int]midClass{}
	for mid, class := range classes {
		if mid != removed {
			copied[mid] = class
		}
	}
	return copied
}
