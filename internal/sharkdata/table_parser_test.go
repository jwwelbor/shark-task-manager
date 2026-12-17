package sharkdata

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// findRepoRootForTableParserTest walks up from the working directory to the
// nearest ancestor containing go.mod, mirroring the repo-root discovery
// pattern used by internal/cli/commands/interaction_prompts_test.go.
func findRepoRootForTableParserTest(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	require.NoError(t, err)
	dir := wd
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatalf("could not locate repo root (go.mod) walking up from %s", wd)
		}
		dir = parent
	}
}

// ---------------------------------------------------------------------------
// AC-T4 / TC-002 support: ParseTierMatrixTable
// ---------------------------------------------------------------------------

// TestParseTierMatrixTable_RealTierContractTable reads feature.md's own
// "## Tier contract" table. tier-matrix.md doesn't exist yet — it is
// T-E34-F08-002's own deliverable — but REQ-F-001 requires it to carry this
// exact table verbatim, so this is genuinely real, already-committed table
// content of the shape ParseTierMatrixTable must handle, not an invented
// fixture. If T-002 ever changes this table's shape, T-002's own set-equality
// test (TC-002) is where that surfaces, not here.
func TestParseTierMatrixTable_RealTierContractTable(t *testing.T) {
	repoRoot := findRepoRootForTableParserTest(t)
	path := filepath.Join(repoRoot, "docs", "plan", "E34-prompt-and-skill-improvements",
		"E34-F08-tier-consistent-gates-and-final-integration-review", "feature.md")
	data, err := os.ReadFile(path)
	require.NoError(t, err, "real feature.md must exist")

	rows, err := ParseTierMatrixTable(data)
	require.NoError(t, err)
	require.Len(t, rows, 3, "expected one TierRow per SIMPLE/STANDARD/COMPLEX")

	byTier := make(map[string]TierRow, len(rows))
	for _, r := range rows {
		byTier[r.Tier] = r
	}
	require.Contains(t, byTier, "SIMPLE")
	require.Contains(t, byTier, "STANDARD")
	require.Contains(t, byTier, "COMPLEX")

	// Full, exact derived sets for all three tiers — not just the COMPLEX/
	// SIMPLE qa-gate contrast — so a later change to the derivation rule (or
	// to the source table) that T-002 doesn't expect fails here first.
	assert.ElementsMatch(t, []string{"feature.md", "research-report.md"}, byTier["SIMPLE"].RequiredArtifacts)
	assert.Equal(t, []string{"code_review", "approval"}, byTier["SIMPLE"].RequiredGates)

	assert.ElementsMatch(t, []string{"spec.md", "test-plan.md"}, byTier["STANDARD"].RequiredArtifacts)
	assert.Equal(t, []string{"code_review", "approval"}, byTier["STANDARD"].RequiredGates)

	assert.ElementsMatch(t, []string{"spec.md", "test-plan.md"}, byTier["COMPLEX"].RequiredArtifacts)
	assert.Equal(t, []string{"code_review", "qa", "approval"}, byTier["COMPLEX"].RequiredGates)
}

func TestParseTierMatrixTable_BlankGateColumnIsTypedError(t *testing.T) {
	for _, tc := range []struct {
		name    string
		fixture []byte
	}{
		{"same-model", []byte(`| Tier | Planning source | Test source | Same-model gate | Separate QA | Final UAT |
|---|---|---|---|---|---|
| SIMPLE | ` + "`feature.md`" + ` | Inline ACs |  | No | Yes |
`)},
		{"separate-qa", []byte(`| Tier | Planning source | Test source | Same-model gate | Separate QA | Final UAT |
|---|---|---|---|---|---|
| SIMPLE | ` + "`feature.md`" + ` | Inline ACs | Combined code review and QA |  | Yes |
`)},
		{"final-uat", []byte(`| Tier | Planning source | Test source | Same-model gate | Separate QA | Final UAT |
|---|---|---|---|---|---|
| SIMPLE | ` + "`feature.md`" + ` | Inline ACs | Combined code review and QA | No |  |
`)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseTierMatrixTable(tc.fixture)
			require.Error(t, err)
			assert.True(t, errors.Is(err, ErrTierGateBlank), "a blank gate column must be a typed error, not an empty RequiredGates")
		})
	}
}

func TestParseTierMatrixTable_UnrecognizedGateValueIsTypedError(t *testing.T) {
	for _, tc := range []struct {
		name    string
		fixture []byte
	}{
		{"separate-qa", []byte(`| Tier | Planning source | Test source | Same-model gate | Separate QA | Final UAT |
|---|---|---|---|---|---|
| SIMPLE | ` + "`feature.md`" + ` | Inline ACs | Combined code review and QA | Maybe | Yes |
`)},
		{"final-uat", []byte(`| Tier | Planning source | Test source | Same-model gate | Separate QA | Final UAT |
|---|---|---|---|---|---|
| SIMPLE | ` + "`feature.md`" + ` | Inline ACs | Combined code review and QA | No | Maybe |
`)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseTierMatrixTable(tc.fixture)
			require.Error(t, err)
			assert.True(t, errors.Is(err, ErrTableRowMalformed))
		})
	}
}

func TestParseTierMatrixTable_TableNotFound(t *testing.T) {
	_, err := ParseTierMatrixTable([]byte("# no tier table here\n"))
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrTableNotFound))
}

func TestParseTierMatrixTable_ZeroDataRows(t *testing.T) {
	fixture := []byte(`| Tier | Planning source | Test source | Same-model gate | Separate QA | Final UAT |
|---|---|---|---|---|---|
`)
	_, err := ParseTierMatrixTable(fixture)
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrTableEmpty))
}

func TestParseTierMatrixTable_NilInput(t *testing.T) {
	_, err := ParseTierMatrixTable(nil)
	require.Error(t, err, "nil input must return a typed error, not panic")
	assert.True(t, errors.Is(err, ErrTableNotFound))
}
