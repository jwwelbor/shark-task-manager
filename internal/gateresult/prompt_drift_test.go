package gateresult

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Workers cannot read this package, so prompt and skill text is their only
// schema. Adding a field here without documenting it there breaks dispatches.
// RemediationSweeps and ChangeImpacts are deprecated ignored compatibility
// fields and intentionally omitted from the worker prompt directive.
var deprecatedIgnoredGateResultFields = map[string]bool{
	"remediation_sweeps": true,
	"change_impacts":     true,
}

func TestBundleDocumentsGateResultFields(t *testing.T) {
	bundle := filepath.Join("..", "sharkdata", "default_data")
	cases := []struct {
		doc   string
		types []any
	}{
		{"prompts/_partials/_gate_result_directive.md", []any{GateResult{}, Finding{}, Kickback{}}},
	}
	for _, c := range cases {
		body, err := os.ReadFile(filepath.Join(bundle, c.doc))
		require.NoError(t, err)
		visible := stripYAMLFrontmatter(string(body))
		for _, value := range c.types {
			assert.Empty(t, undocumentedFields(visible, value), "%s omits %T fields", c.doc, value)
		}
	}
}

func stripYAMLFrontmatter(s string) string {
	if !strings.HasPrefix(s, "---\n") {
		return s
	}
	if idx := strings.Index(s[4:], "\n---\n"); idx >= 0 {
		return s[4+idx+5:]
	}
	return s
}

func undocumentedFields(doc string, value any) []string {
	var missing []string
	typ := reflect.TypeOf(value)
	for i := 0; i < typ.NumField(); i++ {
		name, _, _ := strings.Cut(typ.Field(i).Tag.Get("json"), ",")
		if deprecatedIgnoredGateResultFields[name] {
			continue
		}
		if !strings.Contains(doc, "`"+name+"`") && !strings.Contains(doc, "`"+name+"[]`") {
			missing = append(missing, name)
		}
	}
	return missing
}

func TestUndocumentedFields_ReportsMissingTag(t *testing.T) {
	assert.Equal(t, []string{"target_status", "reason"}, undocumentedFields("only `entity_key` and reason,", Kickback{}))
}

func TestBundleDocumentsSeverityVocabulary(t *testing.T) {
	body, err := os.ReadFile(filepath.Join("..", "sharkdata", "default_data", "prompts/_partials/_gate_result_directive.md"))
	require.NoError(t, err)
	doc := stripYAMLFrontmatter(string(body))

	for _, sev := range []string{"blocker", "critical", "high", "major"} {
		assert.Contains(t, doc, "`"+sev+"`", "directive must document blocking severity %q", sev)
		assert.True(t, IsBlockingSeverity(sev), "blocking severity %q must classify true", sev)
	}
	for _, sev := range []string{"non-blocker", "medium", "minor", "low", "info", "warning"} {
		assert.Contains(t, doc, "`"+sev+"`", "directive must document non-blocking severity %q", sev)
		assert.False(t, IsBlockingSeverity(sev), "non-blocking severity %q must classify false", sev)
	}
}
