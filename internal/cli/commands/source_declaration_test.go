package commands

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

type prodDeclaration struct {
	file      *ast.File
	node      *ast.FuncDecl
	positions *token.FileSet
	src       []byte
}

func findProdDeclaration(t *testing.T, name string) prodDeclaration {
	t.Helper()
	paths, err := filepath.Glob("*.go")
	require.NoError(t, err)
	for _, path := range paths {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		src, err := os.ReadFile(path)
		require.NoError(t, err)
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, path, src, parser.ParseComments)
		require.NoError(t, err)
		if node := findFunc(file, name); node != nil {
			return prodDeclaration{file, node, fset, src}
		}
	}
	t.Fatalf("could not resolve production declaration %q", name)
	return prodDeclaration{}
}

func readProdDeclaration(t *testing.T, name string) string {
	t.Helper()
	d := findProdDeclaration(t, name)
	start := d.positions.Position(d.node.Pos()).Offset
	end := d.positions.Position(d.node.End()).Offset
	return string(d.src[start:end])
}
