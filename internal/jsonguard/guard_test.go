package jsonguard

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// rawDecodeExemptions lists the functions in the evidence packages that may
// call encoding/json decoding directly. internal/runner has its own guard.
var rawDecodeExemptions = map[string]string{
	"gateresult/gateresult.go#Decode":                           "typed decode after CheckMembers",
	"workercontrol/envelope.go#Decode":                          "typed decode after CheckMembers",
	"workercontrol/envelope.go#validateOpaqueJSON":              "untyped value of an envelope already checked whole",
	"gaterun/digest.go#ComputeOperationDigest":                  "untyped value; no case-insensitive field matching",
	"gatepersist/coordinator_transition.go#writeNote":           "untyped value of an envelope already checked whole",
	"gatepersist/summary_provenance.go#VerifySummaryProvenance": "parent-written note metadata into a map",
	"gatepersist/reconcile.go#decodeMetadata":                   "parent-written note metadata into a map",
}

// A reader that decodes directly, or keeps its own member walker, silently
// accepts spellings that the typed decoder collapses into one field.
func TestTC003EvidencePackagesDecodeThroughTheGuard(t *testing.T) {
	used := map[string]bool{}
	for _, dir := range []string{"gatepersist", "gaterun", "gateresult", "workercontrol"} {
		files, err := filepath.Glob(filepath.Join("..", dir, "*.go"))
		require.NoError(t, err)
		require.NotEmpty(t, files)
		for _, file := range files {
			if match, _ := filepath.Match("*_test.go", filepath.Base(file)); !match {
				checkDecodes(t, dir, file, used)
			}
		}
	}
	require.Len(t, used, len(rawDecodeExemptions), "remove exemptions that no longer decode")
}

func checkDecodes(t *testing.T, dir, file string, used map[string]bool) {
	t.Helper()
	parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
	require.NoError(t, err)
	for _, decl := range parsed.Decls {
		name := dir + "/" + filepath.Base(file) + "#"
		if fn, ok := decl.(*ast.FuncDecl); ok {
			name += fn.Name.Name
		}
		if decodesJSONDirectly(decl) {
			require.Contains(t, rawDecodeExemptions, name, "%s decodes JSON without jsonguard", name)
			used[name] = true
		}
	}
}

func decodesJSONDirectly(decl ast.Decl) bool {
	found := false
	ast.Inspect(decl, func(node ast.Node) bool {
		if selector, ok := node.(*ast.SelectorExpr); ok {
			if pkg, ok := selector.X.(*ast.Ident); ok && pkg.Name == "json" {
				found = found || selector.Sel.Name == "Unmarshal" || selector.Sel.Name == "NewDecoder"
			}
		}
		return true
	})
	return found
}
