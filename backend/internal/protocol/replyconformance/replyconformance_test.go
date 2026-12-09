package replyconformance

import (
	"encoding/json"
	"slices"
	"sort"
	"strings"
	"testing"
)

type regionRow struct {
	RegionID *int64 `json:"region_id"`
	Name     string `json:"name"`
}

func int64Pointer(value int64) *int64 { return &value }

func TestCheckerFlagsMissingAndNullRequiredPaths(t *testing.T) {
	cases := []struct {
		name string
		body any
		want []string
	}{
		{"complete", map[string]any{"regions": []any{map[string]any{"region_id": int64(1), "name": "Server 1"}}}, nil},
		{"missing leaf", map[string]any{"regions": []any{map[string]any{"name": "Server 1"}}}, []string{"regions[].region_id"}},
		{"null leaf", map[string]any{"regions": []any{map[string]any{"region_id": nil, "name": "Server 1"}}}, []string{"regions[].region_id"}},
		{"typed rows", map[string]any{"regions": []map[string]any{{"region_id": int64(1), "name": "Server 1"}}}, nil},
		{"struct rows", map[string]any{"regions": []regionRow{{RegionID: int64Pointer(1), Name: "Server 1"}}}, nil},
		{"struct null", map[string]any{"regions": []regionRow{{Name: "Server 1"}}}, []string{"regions[].region_id"}},
		{"missing list", map[string]any{}, []string{"regions", "regions[]", "regions[].name", "regions[].region_id"}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			got := (Checker{}).Check(18, testCase.body)
			sort.Strings(got)
			if strings.Join(got, ",") != strings.Join(testCase.want, ",") {
				t.Fatalf("violations %#v, want %#v", got, testCase.want)
			}
		})
	}
}

func TestCheckerFollowsAnAbsentListParentsRequirement(t *testing.T) {
	base := map[string]any{
		"sub_type":          int64(1),
		"newyear_boss_rank": map[string]any{"infos": []any{}, "my_hurt": int64(0)},
	}
	if violations := (Checker{}).Check(276, base); len(violations) != 0 {
		t.Fatalf("optional absent boss_rank produced %#v", violations)
	}
	base["boss_rank"] = []any{map[string]any{}}
	got := (Checker{}).Check(276, base)
	sort.Strings(got)
	// my_hurt is read only when the element's my_rank is non-zero (Arena.lua:285-288).
	want := []string{"boss_rank[].infos"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("violations %#v, want %#v", got, want)
	}
}

func TestCheckerAppliesOnlyTheSelectedActivityBranch(t *testing.T) {
	worldBoss := map[string]any{"table_id": int64(1026), "details": map[string]any{"level": int64(48)}}
	if violations := (Checker{}).Check(234, worldBoss); len(violations) != 0 {
		t.Fatalf("world boss activity 1026 produced %#v", violations)
	}
	skinWarmUp := map[string]any{"table_id": int64(1129), "details": map[string]any{"base_info": map[string]any{"person_support": int64(1), "is_awards": []any{}}}}
	got := (Checker{}).Check(234, skinWarmUp)
	sort.Strings(got)
	if strings.Join(got, ",") != "details.server_support" {
		t.Fatalf("activity 1129 missing server_support produced %#v", got)
	}
	skinWarmUp["details"].(map[string]any)["server_support"] = int64(1)
	if violations := (Checker{}).Check(234, skinWarmUp); len(violations) != 0 {
		t.Fatalf("complete activity 1129 reply produced %#v", violations)
	}
	jsonNumber := map[string]any{"table_id": float64(1129), "details": map[string]any{"base_info": map[string]any{"person_support": int64(1), "is_awards": []any{}}}}
	if got := (Checker{}).Check(234, jsonNumber); len(got) != 1 || got[0] != "details.server_support" {
		t.Fatalf("float table_id 1129 produced %#v", got)
	}
}

func TestCheckerReportsMappedEventConsumers(t *testing.T) {
	missing := (Checker{}).Check(229, map[string]any{})
	if !slices.Contains(missing, "list") {
		t.Fatalf("MID 229 empty reply produced %#v; the mapped LOAD_ACTIVITIES listener reads list", missing)
	}
	if violations := (Checker{}).Check(229, map[string]any{"list": []any{}}); len(violations) != 0 {
		t.Fatalf("MID 229 list reply produced %#v", violations)
	}
}

// A reply can only be dispatched on one discriminator. Two branch sets made
// the selected one depend on map iteration order, so load refuses them instead.
func TestParseRejectsMoreThanOneOuterDiscriminator(t *testing.T) {
	two := []byte(`{"mids":{"18":{"paths":[],"branches":{"sub_type":{"1":{"status":"CHECKED","paths":[["regions",1]]}},"table_id":{"1":{"status":"CHECKED","paths":[["regions",1]]}}}}}}`)
	if _, err := parse(two); err == nil || !strings.Contains(err.Error(), "MID 18") {
		t.Fatalf("two outer discriminators parsed without a deterministic refusal: %v", err)
	}
	one := []byte(`{"mids":{"18":{"paths":[],"branches":{"sub_type":{"1":{"status":"CHECKED","paths":[["regions",1]]}}}}}}`)
	required, err := parse(one)
	if err != nil {
		t.Fatalf("one outer discriminator refused: %v", err)
	}
	if required[18].discriminator != "sub_type" || len(required[18].branches["1"].paths) != 1 {
		t.Fatalf("parsed obligations=%+v", required[18])
	}
}

func TestCheckerIgnoresMIDsWithoutObligations(t *testing.T) {
	if violations := (Checker{}).Check(20480, nil); len(violations) != 0 {
		t.Fatalf("violations %#v", violations)
	}
}

// provenRepeatedPaths are the only generated paths allowed to repeat a segment;
// each is read as a nested key at the client line cited in the extractor test.
var provenRepeatedPaths = map[string]bool{
	"301:rank_list[].rank_info.rank_info":      true,
	"1572:report.report":                       true,
	"2362:hero_stat[].hero_stat":               true,
	"2362:hero_stat[].hero_stat.stay_pos":      true,
	"2362:info.hero_stat[].hero_stat":          true,
	"2362:info.hero_stat[].hero_stat.stay_pos": true,
	"35:item.item":                             true,
	"35:item.item.star":                        true,
	"35:item.item.table_id":                    true,
	"370:mail_list.mail_list":                  true,
	"370:mail_list.mail_list[]":                true,
	"370:mail_list.mail_list[].category":       true,
	"802:self_info.self_info":                  true,
	"802:self_info.self_info[]":                true,
}

func repeatedSegment(path string) string {
	seen := map[string]bool{}
	for _, part := range strings.Split(strings.ReplaceAll(path, "[]", ""), ".") {
		if part == "" {
			continue
		}
		if seen[part] {
			return part
		}
		seen[part] = true
	}
	return ""
}

// TestGeneratedObligationsHaveNoUnprovenRepeatedPath is the completeness check
// for the extractor's storage-binding repair: it fails when the live embedded
// population grows a repeated path outside the proven table, or when a proven
// entry disappears.
func TestGeneratedObligationsHaveNoUnprovenRepeatedPath(t *testing.T) {
	var document struct {
		MIDs map[string]struct {
			Paths    []json.RawMessage `json:"paths"`
			Branches map[string]map[string]struct {
				Paths []json.RawMessage `json:"paths"`
			} `json:"branches"`
		} `json:"mids"`
	}
	if err := json.Unmarshal(generated, &document); err != nil {
		t.Fatalf("embedded obligations: %v", err)
	}
	found := map[string]bool{}
	for mid, record := range document.MIDs {
		grouped := [][]json.RawMessage{record.Paths}
		for _, values := range record.Branches {
			for _, branch := range values {
				grouped = append(grouped, branch.Paths)
			}
		}
		for _, paths := range grouped {
			for _, raw := range paths {
				var entry []json.RawMessage
				if err := json.Unmarshal(raw, &entry); err != nil || len(entry) < 2 {
					continue
				}
				var path string
				if json.Unmarshal(entry[0], &path) != nil {
					continue
				}
				if repeatedSegment(path) == "" {
					continue
				}
				found[mid+":"+path] = true
			}
		}
	}
	for key := range found {
		if !provenRepeatedPaths[key] {
			t.Fatalf("MID/path %s repeats a segment without client proof", key)
		}
	}
	for key := range provenRepeatedPaths {
		if !found[key] {
			t.Fatalf("proven repeated path %s is no longer generated; update the table", key)
		}
	}
}

type recordingReporter struct {
	helperCalled bool
	failures     []string
}

func (r *recordingReporter) Helper() { r.helperCalled = true }

func (r *recordingReporter) Fatalf(format string, args ...any) {
	r.failures = append(r.failures, format)
}

// TestCheckerAcceptsAMemoirFinalAwardWithoutAwards covers the waived MID 2313
// path: the client's handleRewards runs its callback on a nil awards list
// (SelfPlayer.lua:4324-4330), so the all-mailed or empty draw reply omits it.
func TestCheckerAcceptsAMemoirFinalAwardWithoutAwards(t *testing.T) {
	body := map[string]any{
		"base_info":  map[string]any{"hero_id": int64(1), "is_game_start": int64(0), "now_floor": int64(1), "revive_times": int64(0), "start_pos": int64(1)},
		"drops_info": []any{},
	}
	if violations := (Checker{}).Check(2313, body); len(violations) != 0 {
		t.Fatalf("absent awards produced %#v", violations)
	}
}

// TestCheckerAcceptsAnAddFavorReplyWithoutLegacyDialog covers the waived MID 840
// chain: FavorWindow.lua:264-267 reads partner_dialog only inside its own nil
// guard, and I9_LIBRARY_V1 C4_favor_840 forbids adding that singular dialog.
func TestCheckerAcceptsAnAddFavorReplyWithoutLegacyDialog(t *testing.T) {
	body := map[string]any{"gift_id": int64(50001113)}
	if violations := (Checker{}).Check(840, body); len(violations) != 0 {
		t.Fatalf("absent legacy dialog produced %#v", violations)
	}
}

type omitEmptyReply struct {
	Number    int64          `json:"number,omitempty"`
	Text      string         `json:"text,omitempty"`
	Flag      bool           `json:"flag,omitempty"`
	Pointer   *int64         `json:"pointer,omitempty"`
	Items     []int          `json:"items,omitempty"`
	Lookup    map[string]any `json:"lookup,omitempty"`
	EmptyList [0]string      `json:"empty_list,omitempty"`
	Kept      int64          `json:"kept"`
	KeptText  string         `json:"kept_text"`
	KeptFlag  bool           `json:"kept_flag"`
}

func requiredObligation(paths ...string) obligation {
	raw := make([]json.RawMessage, 0, len(paths))
	for _, path := range paths {
		entry, err := json.Marshal([]any{path, requiredCode})
		if err != nil {
			panic(err)
		}
		raw = append(raw, entry)
	}
	return parseObligation(raw)
}

func violationsFor(reply any, paths ...string) []string {
	var violations []string
	check(requiredObligation(paths...), reply, &violations)
	sort.Strings(violations)
	return violations
}

func TestMemberTreatsOmitEmptyZeroValuesAsAbsent(t *testing.T) {
	cases := []struct {
		name  string
		key   string
		reply omitEmptyReply
		want  bool
	}{
		{"zero number", "number", omitEmptyReply{}, false},
		{"zero text", "text", omitEmptyReply{}, false},
		{"false flag", "flag", omitEmptyReply{}, false},
		{"nil pointer", "pointer", omitEmptyReply{}, false},
		{"empty slice", "items", omitEmptyReply{Items: []int{}}, false},
		{"empty map", "lookup", omitEmptyReply{Lookup: map[string]any{}}, false},
		{"empty array", "empty_list", omitEmptyReply{}, false},
		{"non-zero number", "number", omitEmptyReply{Number: 1}, true},
		{"non-zero text", "text", omitEmptyReply{Text: "value"}, true},
		{"true flag", "flag", omitEmptyReply{Flag: true}, true},
		{"non-empty slice", "items", omitEmptyReply{Items: []int{1}}, true},
		{"non-empty map", "lookup", omitEmptyReply{Lookup: map[string]any{"key": 1}}, true},
		{"zero without omitempty", "kept", omitEmptyReply{}, true},
		{"empty text without omitempty", "kept_text", omitEmptyReply{}, true},
		{"false without omitempty", "kept_flag", omitEmptyReply{}, true},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			value, present := member(testCase.reply, testCase.key)
			if present != testCase.want {
				t.Fatalf("member(%q) present=%v value=%#v, want present=%v", testCase.key, present, value, testCase.want)
			}
		})
	}
}

func TestCheckerRejectsOmitEmptyZeroRequiredFields(t *testing.T) {
	got := violationsFor(omitEmptyReply{Items: []int{}, Lookup: map[string]any{}},
		"number", "text", "flag", "pointer", "items", "lookup", "empty_list")
	want := []string{"empty_list", "flag", "items", "lookup", "number", "pointer", "text"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("violations %#v, want %#v", got, want)
	}
}

func TestCheckerAcceptsOmitEmptyNonZeroAndFieldsWithoutOmitEmpty(t *testing.T) {
	if got := violationsFor(omitEmptyReply{}, "kept", "kept_text", "kept_flag"); len(got) != 0 {
		t.Fatalf("zero fields without omitempty produced %#v", got)
	}
	pointer := int64(7)
	complete := omitEmptyReply{Number: 1, Text: "value", Flag: true, Pointer: &pointer, Items: []int{1}, Lookup: map[string]any{"key": 1}}
	if got := violationsFor(complete, "number", "text", "flag", "pointer", "items", "lookup"); len(got) != 0 {
		t.Fatalf("non-zero omitempty fields produced %#v", got)
	}
}

func TestCheckFailsOnAMissingRequiredPath(t *testing.T) {
	reporter := &recordingReporter{}
	Check(reporter, 18, map[string]any{"regions": []any{map[string]any{"name": "Server 1"}}})
	if !reporter.helperCalled || len(reporter.failures) != 1 {
		t.Fatalf("helper=%v failures=%#v", reporter.helperCalled, reporter.failures)
	}
}
