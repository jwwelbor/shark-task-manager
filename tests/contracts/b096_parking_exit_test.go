package contracts

// B096 plan assertion A8: through the built binary, an unforced parking exit
// reaches nothing the parked-from step could not reach.

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

const (
	b096NotAllowed = "parking exit not allowed"
	b096Research   = "from research"
	b096Admission  = "validated gate result is required"
)

var (
	b096Bug    = []string{"bug", "create", "B096 bug"}
	b096Change = []string{"change", "create", "B096 change"}
	b096Debt   = []string{"td", "create", "B096 debt"}
)

// b096Exit names an entity, the commands that park it and the rejected exit.
type b096Exit struct {
	create   []string
	park     [][]string // arguments after "status", with the key left out
	target   string
	fragment string
}

func b096Set(status string) []string { return []string{"set", status} }

// b096Rejections holds the diagnosis rows and research report rows 4 to 6.
func b096Rejections() map[string]b096Exit {
	advance, blockedOutcome := []string{"advance"}, []string{"advance", "--outcome", "blocked"}
	return map[string]b096Exit{
		"debt_parked_from_research": {create: b096Debt, park: [][]string{advance, b096Set("blocked")},
			target: "triaged", fragment: b096Research},
		"bug_draft_to_repair_plan": {create: b096Bug, park: [][]string{b096Set("blocked")},
			target: "repair_plan", fragment: b096NotAllowed},
		"change_draft_to_code_review": {create: b096Change, park: [][]string{b096Set("blocked")},
			target: "code_review", fragment: b096NotAllowed},
		"debt_identified_to_in_progress": {create: b096Debt, park: [][]string{b096Set("blocked")},
			target: "in_progress", fragment: b096NotAllowed},
		"report_row_4": {create: b096Bug, park: [][]string{advance, blockedOutcome},
			target: "repair_plan", fragment: b096Research},
		"report_row_5": {create: b096Bug, park: [][]string{advance, blockedOutcome},
			target: "development", fragment: b096NotAllowed},
		"report_row_6": {create: b096Bug, park: [][]string{advance, b096Set("on_hold")},
			target: "repair_plan", fragment: b096Research},
	}
}

// b096Unchanged runs a command that must fail without changing the entity or
// writing history.
func (p *b091Project) b096Unchanged(key, fragment string, args ...string) {
	p.t.Helper()
	count := func() (rows int) {
		require.NoError(p.t, p.database().QueryRow(`SELECT COUNT(*) FROM entity_history`).Scan(&rows))
		return rows
	}
	status, rows := p.status(key), count()
	result := p.run(args...)
	require.NotZero(p.t, result.code, "shark %v: %s", args, result.out)
	require.Contains(p.t, result.out, fragment, "shark %v", args)
	require.Equal(p.t, status, p.status(key))
	require.Equal(p.t, rows, count())
}

// b096Parked creates a bug parked in blocked from origin.
func (p *b091Project) b096Parked(origin string) string {
	p.t.Helper()
	return p.parked(b091ResumeCase{origin: origin, parking: "blocked", create: b096Bug})
}

func TestB096ParkedExitRejected(t *testing.T) {
	p := newB091Project(t, b091Binary(t))
	for name, tc := range b096Rejections() {
		t.Run(name, func(t *testing.T) {
			p := p.in(t)
			key := p.create(tc.create...)
			for _, step := range tc.park {
				p.ok(append([]string{"status", step[0], key}, step[1:]...)...)
			}
			p.b096Unchanged(key, tc.fragment, "status", "set", key, tc.target)
		})
	}
}

// b096CommitReport commits a valid research report for a bug in the project.
func (p *b091Project) b096CommitReport(key string) {
	p.t.Helper()
	report := filepath.Join("docs", "plan", "bugs", key+".research-report.md")
	content := "---\nresearch_schema: 2\nrigor: simple\ncategories: [backend]\nrelated_work: false\n---\n" +
		"# Research report\n\n## Scope\nBug scope.\n\n## Research checklist\n" +
		"- [x] `scope_vocabulary` — Evidence: `" + key + ".md`.\n" +
		"- [x] `affected_implementation_or_contract` — Evidence: `source.go`.\n\n" +
		"## Findings\nCause found.\n\n## Decisions\nRepair the cause.\n\n## Sources\n- `source.go`\n"
	require.NoError(p.t, os.MkdirAll(filepath.Join(p.dir, filepath.Dir(report)), 0o700))
	require.NoError(p.t, os.WriteFile(filepath.Join(p.dir, report), []byte(content), 0o600))
	for _, args := range [][]string{{"init", "-b", "main"}, {"add", "--", report}, {"commit", "-m", "Record research"}} {
		flags := []string{"-C", p.dir, "-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null",
			"-c", "user.name=Test", "-c", "user.email=test@example.invalid"}
		out, err := exec.Command("git", append(flags, args...)...).CombinedOutput()
		require.NoError(p.t, err, string(out))
	}
}

func TestB096ParkedExitAllowed(t *testing.T) {
	p := newB091Project(t, b091Binary(t))
	t.Run("research_origin_with_report", func(t *testing.T) {
		p := p.in(t)
		key := p.b096Parked("research")
		p.b096CommitReport(key)
		p.ok("status", "set", key, "repair_plan")
		require.Equal(t, "repair_plan", p.status(key))
	})
	t.Run("development_origin_replan_and_admission", func(t *testing.T) {
		p := p.in(t)
		key := p.b096Parked("development")
		p.b096Unchanged(key, b096Admission, "status", "set", key, "code_review")
		p.ok("status", "set", key, "repair_plan")
		require.Equal(t, "repair_plan", p.status(key))
	})
	for name, command := range map[string][]string{"resume_by_set": {"set"}, "resume_by_advance": {"advance"}} {
		t.Run(name, func(t *testing.T) {
			p := p.in(t)
			key := p.b096Parked("development")
			args := []string{"status", command[0], key}
			if command[0] == "set" {
				args = append(args, "development")
			}
			p.ok(args...)
			require.Equal(t, "development", p.status(key))
		})
	}
	t.Run("force_with_reason", func(t *testing.T) {
		p := p.in(t)
		key := p.b096Parked("draft")
		p.ok("status", "set", key, "code_review", "--force", "--reason", "operator override")
		require.Equal(t, "code_review", p.status(key))
	})
}

// The entity-first commands obey the rule on a gated level. The task commands
// accept only task keys, and the task level has no gate.
func TestB096ParkedExitEntityCommands(t *testing.T) {
	p := newB091Project(t, b091Binary(t))
	t.Run("feature_commands", func(t *testing.T) {
		p := p.in(t)
		key := p.parked(b091ResumeCases[1])
		p.b096Unchanged(key, b096Research, "feature", "set-status", key, "specification")
		p.b096Unchanged(key, b096Research, "feature", "next-status", key, "--status", "specification")
		p.b096Unchanged(key, b096NotAllowed, "feature", "set-status", key, "active")
		p.ok("feature", "next-status", key, "--status", "research")
		require.Equal(t, "research", p.status(key))
	})
	t.Run("task_set_status_ungated", func(t *testing.T) {
		p := p.in(t)
		key := p.parked(b091ResumeCases[2])
		p.ok("task", "set-status", key, "development")
		require.Equal(t, "development", p.status(key))
	})
}
