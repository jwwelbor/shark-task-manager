package commands

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"strings"
	"testing"
)

// TC-025: a Question pause must occur after the per-run log starts.
func TestRunTC025LivenessPrecedesQuestionPreflight(t *testing.T) {
	f, err := parser.ParseFile(token.NewFileSet(), "run_session.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var begin, prepare token.Pos
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Name.Name != "runRun" {
			continue
		}
		begin, prepare = runOrderPositions(fn)
	}
	if begin == token.NoPos || prepare == token.NoPos || begin >= prepare {
		t.Fatal("runRun must begin recording before Question preflight")
	}
}

func TestRunTC025OrderingGuardRejectsReversedCalls(t *testing.T) {
	source, err := os.ReadFile("run_session.go")
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Replace(string(source), "s.begin()", "s.ORDER_PLACEHOLDER()", 1)
	text = strings.Replace(text, "s.prepare(cmd.Context())", "s.begin()", 1)
	text = strings.Replace(text, "s.ORDER_PLACEHOLDER()", "s.prepare(cmd.Context())", 1)
	f, err := parser.ParseFile(token.NewFileSet(), "run_session.go", text, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if ok && fn.Name.Name == "runRun" {
			begin, prepare := runOrderPositions(fn)
			if begin == token.NoPos || prepare == token.NoPos || begin < prepare {
				t.Fatal("ordering guard missed the reversed preflight")
			}
			return
		}
	}
	t.Fatal("runRun missing")
}

func runOrderPositions(fn *ast.FuncDecl) (begin, prepare token.Pos) {
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		id, ok := sel.X.(*ast.Ident)
		if !ok || id.Name != "s" {
			return true
		}
		switch sel.Sel.Name {
		case "begin":
			begin = call.Pos()
		case "prepare":
			prepare = call.Pos()
		}
		return true
	})
	return
}
