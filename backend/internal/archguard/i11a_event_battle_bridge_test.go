package archguard

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

// TestEventBattleModesRegisterBeforeFreeze proves EVENT_BATTLE_BRIDGE_V1 B1/B2:
// composition admits the event rows through Modules.RegisterBattleModes before
// it freezes the registry, and no cmd file admits a row some other way.
func TestEventBattleModesRegisterBeforeFreeze(t *testing.T) {
	root := repoRoot(t)
	mainPath := filepath.Join(root, "cmd", "gxb-api", "main_postgres.go")
	set := token.NewFileSet()
	file, err := parser.ParseFile(set, mainPath, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	registerLine := callLine(set, file, "RegisterBattleModes")
	freezeLine := callLine(set, file, "FreezeModes")
	if registerLine == 0 {
		t.Fatal("main_postgres.go never calls RegisterBattleModes")
	}
	if freezeLine == 0 {
		t.Fatal("main_postgres.go never calls FreezeModes")
	}
	if registerLine > freezeLine {
		t.Fatalf("RegisterBattleModes at line %d runs after FreezeModes at line %d", registerLine, freezeLine)
	}
	err = filepath.WalkDir(filepath.Join(root, "cmd"), func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		walkSet := token.NewFileSet()
		parsed, err := parser.ParseFile(walkSet, path, nil, 0)
		if err != nil {
			return err
		}
		if line := callLine(walkSet, parsed, "RegisterModes"); line != 0 {
			relative, _ := filepath.Rel(root, path)
			t.Errorf("%s calls RegisterModes directly at line %d; use Modules.RegisterBattleModes", relative, line)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// callLine returns the first line where name is called as a bare or selected
// function, or zero when the file never calls it.
func callLine(set *token.FileSet, file *ast.File, name string) int {
	line := 0
	ast.Inspect(file, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok || line != 0 {
			return true
		}
		called := false
		switch callee := call.Fun.(type) {
		case *ast.Ident:
			called = callee.Name == name
		case *ast.SelectorExpr:
			called = callee.Sel.Name == name
		}
		if called {
			line = set.Position(call.Pos()).Line
		}
		return true
	})
	return line
}
