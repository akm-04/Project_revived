package archguard

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

// TestI11AEventFactBridgeObjectiveFactsWireEventObserver proves FB3: every
// production i5.ObjectiveFacts literal in cmd/gxb-api includes the events fact
// observer, so no settled gameplay fact silently skips event_player_facts.
func TestI11AEventFactBridgeObjectiveFactsWireEventObserver(t *testing.T) {
	root := repoRoot(t)
	directory := filepath.Join(root, "cmd", "gxb-api")
	total := 0
	err := filepath.WalkDir(directory, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		set := token.NewFileSet()
		file, err := parser.ParseFile(set, path, nil, 0)
		if err != nil {
			return err
		}
		relative, _ := filepath.Rel(root, path)
		ast.Inspect(file, func(node ast.Node) bool {
			literal, ok := node.(*ast.CompositeLit)
			if !ok || !isSelectorType(literal.Type, "ObjectiveFacts") {
				return true
			}
			total++
			observer := keyValueField(literal, "Observer")
			if observer == nil {
				t.Errorf("%s:%d ObjectiveFacts literal never sets Observer; production facts would not reach events", relative, set.Position(literal.Pos()).Line)
				return true
			}
			var rendered bytes.Buffer
			if err := printer.Fprint(&rendered, set, observer.Value); err != nil {
				t.Errorf("%s:%d cannot render ObjectiveFacts Observer: %v", relative, set.Position(observer.Pos()).Line, err)
				return true
			}
			if !strings.Contains(rendered.String(), "newEventFactObserver") {
				t.Errorf("%s:%d ObjectiveFacts Observer omits the event fact observer: %s", relative, set.Position(observer.Pos()).Line, rendered.String())
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if total == 0 {
		t.Fatal("no ObjectiveFacts literal found in cmd/gxb-api; the guard would pass vacuously")
	}
}

// TestI11AEventFactBridgeProductionServiceAndPurger proves the daily-medal
// Service and the events purge job are wired in the production composition.
func TestI11AEventFactBridgeProductionServiceAndPurger(t *testing.T) {
	root := repoRoot(t)
	set := token.NewFileSet()
	file, err := parser.ParseFile(set, filepath.Join(root, "cmd", "gxb-api", "main_postgres.go"), nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	services := 0
	purgers := 0
	ast.Inspect(file, func(node ast.Node) bool {
		literal, ok := node.(*ast.CompositeLit)
		if !ok {
			return true
		}
		if isQualifiedType(literal.Type, "appi5", "Service") {
			services++
			if keyValueField(literal, "FactObserver") == nil {
				t.Errorf("appi5.Service literal at line %d has no FactObserver; DAILY_QUEST_MEDAL would never be observed", set.Position(literal.Pos()).Line)
			}
		}
		if isQualifiedType(literal.Type, "appevents", "Jobs") {
			purgers++
			if keyValueField(literal, "FactPurger") == nil {
				t.Errorf("appevents.Jobs literal at line %d has no FactPurger; event facts would never be purged", set.Position(literal.Pos()).Line)
			}
		}
		return true
	})
	if services == 0 {
		t.Fatal("no appi5.Service literal found in main_postgres.go")
	}
	if purgers == 0 {
		t.Fatal("no appevents.Jobs literal found in main_postgres.go")
	}
}

func isSelectorType(expr ast.Expr, name string) bool {
	selector, ok := expr.(*ast.SelectorExpr)
	return ok && selector.Sel.Name == name
}

func isQualifiedType(expr ast.Expr, qualifier, name string) bool {
	selector, ok := expr.(*ast.SelectorExpr)
	if !ok || selector.Sel.Name != name {
		return false
	}
	identifier, ok := selector.X.(*ast.Ident)
	return ok && identifier.Name == qualifier
}

func keyValueField(literal *ast.CompositeLit, name string) *ast.KeyValueExpr {
	for _, element := range literal.Elts {
		pair, ok := element.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		key, ok := pair.Key.(*ast.Ident)
		if ok && key.Name == name {
			return pair
		}
	}
	return nil
}
