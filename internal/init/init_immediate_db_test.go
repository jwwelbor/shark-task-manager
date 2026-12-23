package init

import (
	"go/ast"
	"go/parser"
	"go/token"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDatabaseInitUsesInitImmediateDB(t *testing.T) {
	t.Parallel()

	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "database.go", nil, 0)
	require.NoError(t, err)

	var foundImmediate, foundLegacy bool
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		ident, ok := sel.X.(*ast.Ident)
		if !ok || ident.Name != "db" {
			return true
		}
		switch sel.Sel.Name {
		case "InitImmediateDB":
			foundImmediate = true
		case "InitDB":
			foundLegacy = true
		}
		return true
	})

	assert.True(t, foundImmediate, "internal/init/database.go must call db.InitImmediateDB")
	assert.False(t, foundLegacy, "internal/init/database.go must not call legacy db.InitDB")
}
