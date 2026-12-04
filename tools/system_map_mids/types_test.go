package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"testing"
)

func TestFactLiteralsFollowSpreadSliceAndAppend(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "fixture.go", `package fixture
func record(facts []objective.Fact) {
	batch := []objective.Fact{{Kind: objective.CampaignSweepKind}}
	batch = append(batch, objective.Fact{Kind: "CAMPAIGN_TRIAL_WIN"})
	record(batch...)
}`, 0)
	if err != nil {
		t.Fatal(err)
	}
	assignments := fileAssignments(file)
	var spread ast.Expr
	ast.Inspect(file, func(node ast.Node) bool {
		if call, ok := node.(*ast.CallExpr); ok && call.Ellipsis.IsValid() {
			spread = call.Args[0]
		}
		return true
	})
	if spread == nil {
		t.Fatal("fixture spread not found")
	}
	if literals := factLiterals(spread, assignments, 0); len(literals) != 2 {
		t.Fatalf("fact literals = %d, want 2", len(literals))
	}
}
