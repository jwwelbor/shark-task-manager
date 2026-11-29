package contracts

// B104 plan assertion A8: through the built binary, every forward route out of
// feature research needs the research report.

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

const b104Feature = "E01-F01"

// b104WriteReport writes a valid research report beside the feature file.
func (p *b091Project) b104WriteReport(key string) {
	p.t.Helper()
	file, ok := p.decode(p.ok("get", key, "--json"))["path"].(string)
	require.True(p.t, ok, "get %s returned no path", key)
	content := "---\nresearch_schema: 2\nrigor: simple\ncategories: [backend]\nrelated_work: false\n---\n" +
		"# Research report\n\n## Scope\nFeature scope.\n\n## Research checklist\n" +
		"- [x] `scope_vocabulary` — Evidence: `feature.md`.\n" +
		"- [x] `affected_implementation_or_contract` — Evidence: `source.go`.\n" +
		"- [x] `related_work` — Evidence: `epic.md`.\n\n" +
		"## Capability map\n| Capability | Decision |\n|---|---|\n| Gate | REUSE |\n\n" +
		"## Findings\nCause found.\n\n## Decisions\nRepair the cause.\n\n## Sources\n- `source.go`\n"
	report := filepath.Join(p.dir, filepath.Dir(file), "research-report.md")
	require.NoError(p.t, os.MkdirAll(filepath.Dir(report), 0o700))
	require.NoError(p.t, os.WriteFile(report, []byte(content), 0o600))
}

// b104RejectedWithoutReport covers the direct and the parked forward routes.
func b104RejectedWithoutReport() map[string]struct {
	park bool
	args []string
} {
	return map[string]struct {
		park bool
		args []string
	}{
		"advance_simple": {args: []string{"status", "advance", b104Feature, "--outcome", "simple"}},
		"set_status":     {args: []string{"status", "set", b104Feature, "task_generation"}},
		"parked_exit":    {park: true, args: []string{"status", "set", b104Feature, "task_generation"}},
	}
}

func TestB104FeatureResearchNeedsReport(t *testing.T) {
	p := newB091Project(t, b091Binary(t))
	for name, tc := range b104RejectedWithoutReport() {
		t.Run(name, func(t *testing.T) {
			p := p.in(t)
			p.place(b104Feature, "research")
			if tc.park {
				p.place(b104Feature, "blocked")
			}
			p.b096Unchanged(b104Feature, b096Research, tc.args...)
		})
	}
	t.Run("fail_needs_no_report", func(t *testing.T) {
		p := p.in(t)
		p.place(b104Feature, "research")
		p.ok("status", "advance", b104Feature, "--outcome", "fail")
		require.Equal(t, "assessment", p.status(b104Feature))
	})
	t.Run("simple_with_report", func(t *testing.T) {
		p := p.in(t)
		p.place(b104Feature, "research")
		p.b104WriteReport(b104Feature)
		p.ok("status", "advance", b104Feature, "--outcome", "simple")
		require.Equal(t, "task_generation", p.status(b104Feature))
	})
}

func TestB104TechDebtWontFixNeedsNoReport(t *testing.T) {
	p := newB091Project(t, b091Binary(t))
	key := p.create("td", "create", "B104 debt")
	p.place(key, "research")
	p.ok("status", "advance", key, "--outcome", "wont_fix")
	require.Equal(t, "wont_fix", p.status(key))
}
