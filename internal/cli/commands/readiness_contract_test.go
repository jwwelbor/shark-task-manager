package commands

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	e34Plan  = "docs/plan/E34-prompt-and-skill-improvements/"
	e34Demo  = e34Plan + "E34-F02-evidence-based-demo-script-skill/"
	demoBody = "internal/sharkdata/default_data/skills/demo-script/SKILL.md"
	demoVerb = "skills/shark-rider/verbs/demo.md"
)

var (
	readinessSection = regexp.MustCompile(`(?ms)^## I-01 ReadinessEvidence v1\s*$\n(.*?)(?:^## )`)
	readinessField   = regexp.MustCompile("(?m)^\\| `([^`]+)` \\|")
	inlineField      = regexp.MustCompile("`([^`]+)`")
)

var readinessFields = []string{
	"assessor_verdict",
	"owner_decision",
	"open_conditions",
	"gate_mode",
	"activation_owner",
	"closure_key",
	"counterpart_status",
	"review_basis",
	"demonstrability_disposition",
}

var readinessAnchorConsumers = []string{
	e34Demo + "feature.md",
	e34Demo + "spec.md",
	e34Demo + "test-plan.md",
	e34Demo + "tasks/T-E34-F02-002.md",
	e34Demo + "tasks/T-E34-F02-003.md",
	e34Plan + "E34-F03-deliverable-feature-decomposition-and-staged-integ/spec.md",
	demoBody,
	demoVerb,
}

// A mirror without a terminator lists its fields in a table.
var readinessMirrors = []struct{ path, marker, terminator string }{
	{path: e34Demo + "feature.md", marker: "E34-F02 consumes this exact nine-field readiness shape read-only:"},
	{
		path:       e34Demo + "spec.md",
		marker:     "The procedure reads these nine values without transforming their meaning:",
		terminator: ". It reads current counterpart status",
	},
	{path: demoBody, marker: "Record these nine fields without changing their meaning:"},
	{
		path:       demoVerb,
		marker:     "read these nine fields without changing their meanings:",
		terminator: ". Read counterpart status",
	},
}

func fieldNames(pattern *regexp.Regexp, text string) []string {
	matches := pattern.FindAllStringSubmatch(text, -1)
	fields := make([]string, 0, len(matches))
	for _, match := range matches {
		fields = append(fields, match[1])
	}
	return fields
}

func canonicalReadinessFields(t *testing.T, document string) []string {
	t.Helper()
	sections := readinessSection.FindAllStringSubmatch(document, -1)
	require.Len(t, sections, 1, "canonical I-01 section must occur exactly once")
	return fieldNames(readinessField, sections[0][1])
}

func tableFields(t *testing.T, document, marker string) []string {
	t.Helper()
	_, after, found := strings.Cut(document, marker)
	require.True(t, found, "missing table marker %q", marker)
	tableAt := strings.Index(after, "| Field |")
	require.NotEqual(t, -1, tableAt, "missing field table after %q", marker)
	table, _, _ := strings.Cut(after[tableAt:], "\n\n")
	return fieldNames(readinessField, table)
}

func inlineFields(t *testing.T, document, marker, terminator string) []string {
	t.Helper()
	_, after, found := strings.Cut(strings.Join(strings.Fields(document), " "), marker)
	require.True(t, found, "missing inline marker %q", marker)
	declaration, _, found := strings.Cut(after, terminator)
	require.True(t, found, "missing inline terminator %q", terminator)
	return fieldNames(inlineField, declaration)
}

// TestI01ReadinessContract_TC_I_01_READINESS_SYMMETRY is the shared structural
// guard for the I-01 producer/consumer contract. It prevents a source-anchor or
// contract-test migration from updating only one documentation surface.
func TestI01ReadinessContract_TC_I_01_READINESS_SYMMETRY(t *testing.T) {
	repoRoot := findRepoRootForInteractionTest(t)
	read := func(path string) string {
		t.Helper()
		body, err := os.ReadFile(filepath.Join(repoRoot, path))
		require.NoError(t, err, "%s must exist", path)
		return string(body)
	}

	architecture := read(e34Plan + "architecture.md")
	require.Equal(t, readinessFields, canonicalReadinessFields(t, architecture),
		"canonical I-01 field set and order must not drift")
	t.Run("counterfactual field mutations are detected", func(t *testing.T) {
		assertCanonicalMutationsDetected(t, architecture)
	})

	interactionMap := read(e34Plan + "E34-interaction-map.md")
	require.Contains(t, interactionMap, "### I-01 readiness evidence shape")
	require.Contains(t, interactionMap, "architecture.md#i-01-readinessevidence-v1")
	for _, path := range readinessAnchorConsumers {
		require.Contains(t, read(path), "E34-interaction-map.md#i-01-readiness-evidence-shape", path)
	}

	for _, mirror := range readinessMirrors {
		content := read(mirror.path)
		var fields []string
		if mirror.terminator == "" {
			fields = tableFields(t, content, mirror.marker)
		} else {
			fields = inlineFields(t, content, mirror.marker, mirror.terminator)
		}
		require.Equal(t, readinessFields, fields, "%s must mirror the exact I-01 field set and order", mirror.path)
	}
	t.Run("counterfactual consumer mutations are detected", assertConsumerMutationsDetected)

	for _, path := range append([]string{
		e34Plan + "E34-interaction-map.md",
		e34Plan + "E34-F08-tier-consistent-gates-and-final-integration-review/feature.md",
	}, readinessAnchorConsumers...) {
		content := read(path)
		require.Contains(t, content, "TC-I-01-READINESS-SYMMETRY", path)
		assert.NotContains(t, content, "shared contract-test pointer is **TC-002**", path)
	}
	assertNoLegacyReadinessPointers(t, filepath.Join(repoRoot, e34Plan))
}

func assertCanonicalMutationsDetected(t *testing.T, architecture string) {
	for name, mutation := range map[string]string{
		"removed": strings.Replace(architecture, "| `owner_decision` |", "| owner decision removed |", 1),
		"renamed": strings.Replace(architecture, "`gate_mode`", "`readiness_mode`", 1),
		"added":   strings.Replace(architecture, "| `open_conditions` |", "| `unexpected_field` | Added field |\n| `open_conditions` |", 1),
	} {
		t.Run(name, func(t *testing.T) {
			assert.NotEqual(t, readinessFields, canonicalReadinessFields(t, mutation))
		})
	}
}

func assertConsumerMutationsDetected(t *testing.T) {
	fixture := "fields: `assessor_verdict`, `owner_decision`, `open_conditions`. End"
	want := []string{"assessor_verdict", "owner_decision", "open_conditions"}
	require.Equal(t, want, inlineFields(t, fixture, "fields:", ". End"))
	for name, mutation := range map[string]string{
		"removed": strings.Replace(fixture, ", `owner_decision`", "", 1),
		"renamed": strings.Replace(fixture, "`owner_decision`", "`approval_decision`", 1),
		"added":   strings.Replace(fixture, ". End", ", `consumer_only`. End", 1),
	} {
		t.Run(name, func(t *testing.T) {
			assert.NotEqual(t, want, inlineFields(t, mutation, "fields:", ". End"))
		})
	}
}

func assertNoLegacyReadinessPointers(t *testing.T, root string) {
	t.Helper()
	require.NoError(t, filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
		require.NoError(t, walkErr)
		if entry.IsDir() || filepath.Ext(path) != ".md" {
			return nil
		}
		body, err := os.ReadFile(path)
		require.NoError(t, err)
		for _, stale := range []string{
			"E34-F03-deliverable-feature-decomposition-and-staged-integ/test-plan.md#TC-002",
			"exact I-01 shape source and TC-002",
			"shared contract-test pointer is **TC-002**",
		} {
			assert.NotContains(t, string(body), stale, "%s contains a stale I-01 test pointer", path)
		}
		return nil
	}))
}
