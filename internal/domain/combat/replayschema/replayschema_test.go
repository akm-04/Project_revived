package replayschema

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	// Copied from the accepted schema directory named in LEAD_REVIEW.md
	// (work/i11/stages/I11A_CONTROL_CORE/design/replay_report_schema_v1).
	acceptedSchemaSHA256  = "3de78b0a13ee83e060f3c053514e659a588f23c8f292596c9c715b39aaec7ca6"
	acceptedCheckerSHA256 = "55fa93768cfd801720450a036d8403c4ab9613b2851f1ed7d009dad6f1d2bee5"
	largestFixture        = "testdata/valid/top_floor_task_mode5.json"
)

var invalidFixtureRules = map[string]Rule{
	"invalid_duplicate_key.json":         RuleDuplicateMember,
	"invalid_empty_object.json":          RuleMissingField,
	"invalid_fighter_null.json":          RuleNull,
	"invalid_hero_missing_required.json": RuleVariant,
	"invalid_malformed_hero.json":        RuleVariant,
	"invalid_missing_fighter_field.json": RuleMissingField,
	"invalid_nonfinite_number.json":      RuleNonFiniteNumber,
	"invalid_null_hero_field.json":       RuleVariant,
	"invalid_over_budget.json":           RuleBudget,
	"invalid_unknown_key.json":           RuleUnknownField,
}

func TestValidateFixtures(t *testing.T) {
	validPaths := fixturePaths(t, "testdata/valid")
	if len(validPaths) != 18 {
		t.Fatalf("valid fixtures: got %d, want 18", len(validPaths))
	}
	for _, path := range validPaths {
		raw := readFixture(t, path)
		if err := Validate(raw); err != nil {
			t.Errorf("%s: rejected valid report: %v", path, err)
		}
	}

	invalidPaths := fixturePaths(t, "testdata/invalid")
	if len(invalidPaths) != len(invalidFixtureRules) {
		t.Fatalf("invalid fixtures: got %d, want %d", len(invalidPaths), len(invalidFixtureRules))
	}
	for _, path := range invalidPaths {
		name := filepath.Base(path)
		wanted, known := invalidFixtureRules[name]
		if !known {
			t.Errorf("%s: no expected rule recorded", name)
			continue
		}
		err := Validate(readFixture(t, path))
		failure := asValidationError(t, err)
		if failure == nil {
			t.Errorf("%s: accepted invalid report", name)
			continue
		}
		if failure.Rule != wanted {
			t.Errorf("%s: rule %s, want %s (%v)", name, failure.Rule, wanted, failure)
		}
	}
}

func TestRejectsOversizeBeforeParse(t *testing.T) {
	raw := bytes.Repeat([]byte{'x'}, acceptedSchema.budgets.MaxBytes+1)
	failure := asValidationError(t, Validate(raw))
	if failure == nil || failure.Rule != RuleBudget {
		t.Fatalf("got %v, want rule %s", failure, RuleBudget)
	}
}

func TestRejectsByteOrderMark(t *testing.T) {
	raw := append(append([]byte{}, utf8ByteOrderMark...), readFixture(t, largestFixture)...)
	failure := asValidationError(t, Validate(raw))
	if failure == nil || failure.Rule != RuleEncoding {
		t.Fatalf("got %v, want rule %s", failure, RuleEncoding)
	}
}

func TestRejectsInvalidUTF8(t *testing.T) {
	failure := asValidationError(t, Validate([]byte{'{', '"', 'a', '"', ':', '"', 0xff, '"', '}'}))
	if failure == nil || failure.Rule != RuleEncoding {
		t.Fatalf("got %v, want rule %s", failure, RuleEncoding)
	}
}

func TestRejectsEmptyBody(t *testing.T) {
	failure := asValidationError(t, Validate(nil))
	if failure == nil || failure.Rule != RuleSyntax {
		t.Fatalf("got %v, want rule %s", failure, RuleSyntax)
	}
}

func TestRejectsTrailingData(t *testing.T) {
	raw := append(readFixture(t, largestFixture), []byte(" {}")...)
	failure := asValidationError(t, Validate(raw))
	if failure == nil || failure.Rule != RuleSyntax {
		t.Fatalf("got %v, want rule %s", failure, RuleSyntax)
	}
}

func TestRejectsDuplicateMembers(t *testing.T) {
	failure := asValidationError(t, Validate([]byte(`{"fighter":{},"fighter":{},"star":0}`)))
	if failure == nil || failure.Rule != RuleDuplicateMember {
		t.Fatalf("got %v, want rule %s", failure, RuleDuplicateMember)
	}
	if failure.Path != "$" {
		t.Errorf("path %q, want $", failure.Path)
	}
}

func TestRejectsNonFiniteNumber(t *testing.T) {
	failure := asValidationError(t, Validate([]byte(`{"fighter":{},"star":1e999}`)))
	if failure == nil || failure.Rule != RuleNonFiniteNumber {
		t.Fatalf("got %v, want rule %s", failure, RuleNonFiniteNumber)
	}
}

func TestRejectsDepthBeyondBudget(t *testing.T) {
	raw := strings.Repeat("[", acceptedSchema.budgets.MaxDepth+1) + "0" + strings.Repeat("]", acceptedSchema.budgets.MaxDepth+1)
	failure := asValidationError(t, Validate([]byte(raw)))
	if failure == nil || failure.Rule != RuleDepth {
		t.Fatalf("got %v, want rule %s", failure, RuleDepth)
	}
}

func TestRejectsNodesBeyondBudget(t *testing.T) {
	raw := "[" + strings.Repeat("0,", acceptedSchema.budgets.MaxNodes) + "0]"
	failure := asValidationError(t, Validate([]byte(raw)))
	if failure == nil || failure.Rule != RuleNodes {
		t.Fatalf("got %v, want rule %s", failure, RuleNodes)
	}
}

func TestRejectsNullValue(t *testing.T) {
	document := decodeFixture(t, largestFixture)
	document["fighter"] = nil
	failure := asValidationError(t, Validate(encodeFixture(t, document)))
	if failure == nil || failure.Rule != RuleNull || failure.Path != "$.fighter" {
		t.Fatalf("got %v, want rule %s at $.fighter", failure, RuleNull)
	}
}

func TestRejectsIntegerSpelledAsFloatOrBoolean(t *testing.T) {
	for _, value := range []string{"0.0", "1e0", "true", "null"} {
		raw := bytes.Replace(readFixture(t, "testdata/valid/memoir.json"), []byte(`"star":0`), []byte(`"star":`+value), 1)
		failure := asValidationError(t, Validate(raw))
		if failure == nil || failure.Path != "$.star" {
			t.Errorf("star=%s: got %v, want a rejection at $.star", value, failure)
		}
	}
}

func TestRejectsUnknownTopLevelMember(t *testing.T) {
	raw := bytes.Replace(readFixture(t, "testdata/valid/memoir.json"), []byte(`"star":0`), []byte(`"star":0,"bogus":1`), 1)
	failure := asValidationError(t, Validate(raw))
	if failure == nil || failure.Rule != RuleUnknownField || failure.Path != "$" {
		t.Fatalf("got %v, want rule %s at $", failure, RuleUnknownField)
	}
}

func TestRejectsMixedHeroShape(t *testing.T) {
	document := decodeFixture(t, largestFixture)
	fighterMap(t, document, "A|1")["hero"].(map[string]any)["pet_id"] = float64(1)
	failure := asValidationError(t, Validate(encodeFixture(t, document)))
	if failure == nil || failure.Rule != RuleVariant || !strings.Contains(failure.Path, ".hero") {
		t.Fatalf("got %v, want rule %s on a hero", failure, RuleVariant)
	}
}

func TestSemanticPlayerContext(t *testing.T) {
	document := decodeFixture(t, largestFixture)
	fighterMap(t, document, "A|1")["hero"].(map[string]any)["player_id"] = float64(424242)
	failure := asValidationError(t, Validate(encodeFixture(t, document)))
	if failure == nil || failure.Rule != RuleSemantic || !strings.HasSuffix(failure.Path, ".hero.player_id") {
		t.Fatalf("got %v, want a semantic rejection on hero.player_id", failure)
	}
}

func TestSemanticAttackUnitOwner(t *testing.T) {
	document := decodeFixture(t, largestFixture)
	firstAttackUnit(t, document, "A|1")["fighter"] = "A|2"
	failure := asValidationError(t, Validate(encodeFixture(t, document)))
	if failure == nil || failure.Rule != RuleSemantic || !strings.HasSuffix(failure.Path, ".units[0].fighter") {
		t.Fatalf("got %v, want a semantic rejection on a unit owner", failure)
	}
}

func TestSemanticAttackUnitInitialTarget(t *testing.T) {
	document := decodeFixture(t, largestFixture)
	firstAttackUnit(t, document, "A|1")["initTarget"] = "A|999"
	failure := asValidationError(t, Validate(encodeFixture(t, document)))
	if failure == nil || failure.Rule != RuleSemantic || !strings.HasSuffix(failure.Path, ".units[0].initTarget") {
		t.Fatalf("got %v, want a semantic rejection on a unit target", failure)
	}
}

func TestSemanticQueueTarget(t *testing.T) {
	document := decodeFixture(t, largestFixture)
	queueEntry := firstQueueEntry(t, document, "A|1")
	queueEntry["targets"].([]any)[0] = "A|999"
	failure := asValidationError(t, Validate(encodeFixture(t, document)))
	if failure == nil || failure.Rule != RuleSemantic || !strings.HasSuffix(failure.Path, ".targets[0]") {
		t.Fatalf("got %v, want a semantic rejection on a queue target", failure)
	}
}

func TestEmbeddedCopiesMatchAcceptedSource(t *testing.T) {
	if digest := sha256.Sum256(embeddedSchema); hex.EncodeToString(digest[:]) != acceptedSchemaSHA256 {
		t.Errorf("embedded schema digest %x, want %s", digest, acceptedSchemaSHA256)
	}
	checker, err := os.ReadFile("testdata/check_schema.py")
	if err != nil {
		t.Fatalf("read checker: %v", err)
	}
	if digest := sha256.Sum256(checker); hex.EncodeToString(digest[:]) != acceptedCheckerSHA256 {
		t.Errorf("checker digest %x, want %s", digest, acceptedCheckerSHA256)
	}
}

func TestFighterExtensionAllowlistIsComplete(t *testing.T) {
	fighter, known := acceptedSchema.definitions["fighter"]
	if !known {
		t.Fatal("fighter definition is missing")
	}
	recordFields := make(map[string]struct{})
	for name, field := range fighter.fields {
		if field.kind == kindRecords {
			recordFields[name] = struct{}{}
		}
	}
	optional := make(map[string]struct{}, len(fighter.optional))
	for _, name := range fighter.optional {
		optional[name] = struct{}{}
	}
	if len(acceptedSchema.extensionKeys) != 70 {
		t.Fatalf("extension_keys: got %d, want 70", len(acceptedSchema.extensionKeys))
	}
	for _, name := range acceptedSchema.extensionKeys {
		if _, isRecords := recordFields[name]; !isRecords {
			t.Errorf("extension key %q is not a records field", name)
		}
		if _, isOptional := optional[name]; !isOptional {
			t.Errorf("extension key %q is not optional", name)
		}
		delete(recordFields, name)
	}
	for leftover := range recordFields {
		t.Errorf("records field %q is missing from extension_keys", leftover)
	}
}

func TestFighterIndexGrammar(t *testing.T) {
	accepted := []string{"A|1", "B|999", "A|9999"}
	for _, key := range accepted {
		if !fighterIndexPattern.MatchString(key) {
			t.Errorf("%q should be a fighter index", key)
		}
	}
	rejected := []string{"A|0", "A|10000", "C|1", "A1", "a|1", "A|"}
	for _, key := range rejected {
		if fighterIndexPattern.MatchString(key) {
			t.Errorf("%q should not be a fighter index", key)
		}
	}
}

func TestRejectsMalformedFighterIndex(t *testing.T) {
	document := decodeFixture(t, largestFixture)
	fighters := document["fighter"].(map[string]any)
	fighters["A|0"] = fighters["A|1"]
	failure := asValidationError(t, Validate(encodeFixture(t, document)))
	if failure == nil || failure.Rule != RulePattern {
		t.Fatalf("got %v, want a pattern rejection", failure)
	}
}

func TestRejectsMalformedFrameKey(t *testing.T) {
	document := decodeFixture(t, largestFixture)
	fighter := fighterMap(t, document, "A|1")
	walkState := fighter["walk_state"].(map[string]any)
	for key, value := range walkState {
		delete(walkState, key)
		walkState["frame"] = value
		break
	}
	failure := asValidationError(t, Validate(encodeFixture(t, document)))
	if failure == nil || failure.Rule != RulePattern || !strings.HasSuffix(failure.Path, ".walk_state") {
		t.Fatalf("got %v, want a frame key rejection", failure)
	}
}

func TestRejectsObjectWhereArrayIsCanonical(t *testing.T) {
	document := decodeFixture(t, largestFixture)
	fighterMap(t, document, "A|1")["skills"] = map[string]any{"bogus": float64(1)}
	failure := asValidationError(t, Validate(encodeFixture(t, document)))
	if failure == nil || failure.Rule != RuleType || !strings.HasSuffix(failure.Path, ".skills") {
		t.Fatalf("got %v, want an array-shape rejection", failure)
	}
}

func TestRejectsValueOutsideEnum(t *testing.T) {
	document := decodeFixture(t, largestFixture)
	fighterMap(t, document, "A|1")["is_main_role"] = float64(2)
	failure := asValidationError(t, Validate(encodeFixture(t, document)))
	if failure == nil || failure.Rule != RuleBound || !strings.HasSuffix(failure.Path, ".is_main_role") {
		t.Fatalf("got %v, want an enum rejection", failure)
	}
}

func fixturePaths(t testing.TB, directory string) []string {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(directory, "*.json"))
	if err != nil {
		t.Fatalf("glob %s: %v", directory, err)
	}
	return paths
}

func readFixture(t testing.TB, path string) []byte {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return raw
}

func decodeFixture(t *testing.T, path string) map[string]any {
	t.Helper()
	var document map[string]any
	if err := json.Unmarshal(readFixture(t, path), &document); err != nil {
		t.Fatalf("decode %s: %v", path, err)
	}
	return document
}

func encodeFixture(t *testing.T, document map[string]any) []byte {
	t.Helper()
	raw, err := json.Marshal(document)
	if err != nil {
		t.Fatalf("encode fixture: %v", err)
	}
	return raw
}

func fighterMap(t *testing.T, document map[string]any, key string) map[string]any {
	t.Helper()
	fighters, isObject := document["fighter"].(map[string]any)
	if !isObject {
		t.Fatal("fighter is not an object")
	}
	fighter, known := fighters[key].(map[string]any)
	if !known {
		t.Fatalf("fighter %q is missing", key)
	}
	return fighter
}

func firstQueueEntry(t *testing.T, document map[string]any, key string) map[string]any {
	t.Helper()
	skills, isArray := fighterMap(t, document, key)["skills"].([]any)
	if !isArray || len(skills) == 0 {
		t.Fatalf("fighter %q has no skills", key)
	}
	queue, isArray := skills[0].(map[string]any)["queue"].([]any)
	if !isArray || len(queue) == 0 {
		t.Fatalf("fighter %q has no queue", key)
	}
	entry, isObject := queue[0].(map[string]any)
	if !isObject {
		t.Fatalf("fighter %q queue entry is not an object", key)
	}
	return entry
}

func firstAttackUnit(t *testing.T, document map[string]any, key string) map[string]any {
	t.Helper()
	units, isArray := firstQueueEntry(t, document, key)["units"].([]any)
	if !isArray || len(units) == 0 {
		t.Fatalf("fighter %q queue entry has no units", key)
	}
	unit, isObject := units[0].(map[string]any)
	if !isObject {
		t.Fatalf("fighter %q unit is not an object", key)
	}
	return unit
}

func asValidationError(t *testing.T, err error) *Error {
	t.Helper()
	if err == nil {
		return nil
	}
	var failure *Error
	if !errors.As(err, &failure) {
		t.Fatalf("error %v is not a *replayschema.Error", err)
	}
	return failure
}
