package contracts

import (
	"go/ast"
	"go/parser"
	"go/token"
	"testing"
)

func TestTC002TeardownGuardRequiresStderr(t *testing.T) {
	for _, tc := range []struct {
		writer string
		want   bool
	}{{"Stderr", true}, {"Stdout", false}} {
		src := "package p; func run() { defer s.teardown(ctx, os." + tc.writer + ") }"
		file, err := parser.ParseFile(token.NewFileSet(), "fixture.go", src, 0)
		if err != nil {
			t.Fatal(err)
		}
		fn := file.Decls[0].(*ast.FuncDecl)
		if got := e40I03DefersTeardownWithStderr(fn); got != tc.want {
			t.Errorf("writer %s: got %v, want %v", tc.writer, got, tc.want)
		}
	}
}
