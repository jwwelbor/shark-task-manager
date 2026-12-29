package modelclass_test

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/modelclass"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTC26a_ModelClassAllAndValidity(t *testing.T) {
	all := modelclass.All()
	require.Equal(t, []string{"deep", "balanced", "fast"}, all)

	// Defensive copy: mutating returned slice must not affect subsequent calls.
	all[0] = "mutated"
	assert.Equal(t, []string{"deep", "balanced", "fast"}, modelclass.All())

	tests := []struct {
		name string
		in   string
		want bool
	}{
		{name: "deep valid", in: "deep", want: true},
		{name: "balanced valid", in: "balanced", want: true},
		{name: "fast valid", in: "fast", want: true},
		{name: "empty rejected", in: "", want: false},
		{name: "uppercase DEEP rejected", in: "DEEP", want: false},
		{name: "mixed case Balanced rejected", in: "Balanced", want: false},
		{name: "medium rejected", in: "medium", want: false},
		{name: "frontier rejected", in: "frontier", want: false},
		{name: "leading whitespace rejected", in: " deep", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, modelclass.IsValid(tt.in))
		})
	}
}

func TestTC26a_ModelClassStdlibOnlyImports(t *testing.T) {
	_, thisFile, _, ok := runtime.Caller(0)
	require.True(t, ok)
	dir := filepath.Dir(thisFile)

	entries, err := os.ReadDir(dir)
	require.NoError(t, err)

	fset := token.NewFileSet()
	checked := 0
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		checked++
		file, err := parser.ParseFile(fset, filepath.Join(dir, name), nil, parser.ImportsOnly)
		require.NoError(t, err)
		for _, imp := range file.Imports {
			importPath := strings.Trim(imp.Path.Value, `"`)
			assert.NotContains(t, importPath, ".",
				"internal/modelclass/%s must import stdlib only, found %q", name, importPath)
		}
	}
	assert.Greater(t, checked, 0, "expected at least one non-test Go file in internal/modelclass")
}
