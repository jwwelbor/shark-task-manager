package templates

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const makeInvocationExpr = `(?:[A-Za-z_][A-Za-z0-9_]*=[^ \t;|` + "`" + `]+[ \t]+)*make[ \t]+(-[A-Za-z]|[a-z][a-z0-9_-]*)`

var (
	fencedMakeCommand = regexp.MustCompile(`(^[ \t]*|(?:&&|\|\||;|\|)[ \t]*)` + makeInvocationExpr)
	inlineMakeCommand = regexp.MustCompile("(`|(?:&&|\\|\\||;|\\|)[ \\t]*|\\brun[ \\t]+)" + makeInvocationExpr)
	// Only the two project-bootstrap research templates contain illustrative {e.g. `make ...`} rows.
	scaffoldMakeExampleFiles = map[string]bool{
		"skills/research/workflows/brownfield-analysis.md": true,
		"skills/research/workflows/greenfield-scaffold.md": true,
	}
)

func nextFenceState(fence, line string) (string, bool) {
	trimmed := strings.TrimLeft(line, " \t")
	marker := ""
	switch {
	case strings.HasPrefix(trimmed, "```"):
		marker = "```"
	case strings.HasPrefix(trimmed, "~~~"):
		marker = "~~~"
	default:
		return fence, false
	}
	if fence == "" {
		return marker, true
	}
	if fence == marker {
		return "", true
	}
	return fence, false
}

func prescribesMakeCommand(relPath, line string, inFence bool) bool {
	if scaffoldMakeExampleFiles[relPath] && (strings.Contains(line, "{e.g.") || strings.Contains(line, "{the full gate, e.g.")) {
		return false
	}
	return (inFence && fencedMakeCommand.MatchString(line)) || inlineMakeCommand.MatchString(line)
}

// Quality commands belong to the client project, which may not have make or Go.
func TestTC007_RenderedDevelopmentPromptsUseLocalQualityGate(t *testing.T) {
	forEachDevelopmentRender(t, func(t *testing.T, _ developmentPrompt, rendered string) {
		resolveIdx := strings.Index(rendered, "RESOLVE THE QUALITY GATE")
		exitIdx := strings.Index(rendered, "EXIT GATE:")
		require.GreaterOrEqual(t, resolveIdx, 0)
		require.Greater(t, exitIdx, resolveIdx)
		for _, want := range []string{
			"the **Quality Gate** section of `docs/architecture/tech-stack.md`",
			"including pre-checks, in the order it lists them",
			"run any additional mandatory gate commands",
			"surface any conflict",
			"When that **Quality Gate** section is missing or a placeholder",
			"fails or cannot run",
			"preserve its bounded diagnostic output",
			"do not start a later, broader command or any review dispatch",
		} {
			require.Contains(t, rendered, want)
		}
		require.NotContains(t, rendered, "check-file-length")
		require.NotContains(t, rendered, "Go source")
		require.NotContains(t, rendered, "{{include:")
	})
}

func TestBundledWorkflowSkillsReconcileLocalQualityGate(t *testing.T) {
	bundle := filepath.Join("..", "sharkdata", "default_data")
	parallelRaw, err := os.ReadFile(filepath.Join(bundle, "skills", "shark-attack", "workflows", "parallel-team.md"))
	require.NoError(t, err)
	parallel := strings.Join(strings.Fields(string(parallelRaw)), " ")
	for _, want := range []string{
		"the **Quality Gate** section of `docs/architecture/tech-stack.md`",
		"reconciled with `CLAUDE.md`, `AGENTS.md`, `docs/architecture/coding-standards.md`, and `docs/architecture/test-gate.md`, surfacing conflicts",
		"when missing or a placeholder, resolved from those sources or the repository's documented build/task targets in that order",
	} {
		require.Equal(t, 2, strings.Count(parallel, want), "parallel-team.md must contain %q at both gate sites", want)
	}

	qaRaw, err := os.ReadFile(filepath.Join(bundle, "skills", "quality", "workflows", "qa-testing.md"))
	require.NoError(t, err)
	qa := strings.Join(strings.Fields(string(qaRaw)), " ")
	for _, want := range []string{
		"the **Quality Gate** section of `docs/architecture/tech-stack.md`",
		"include any additional mandatory gate commands and surface conflicts",
		"when that section is missing or a placeholder",
		"stage-applicable pre-checks, format, lint, and test commands",
	} {
		require.Contains(t, qa, want)
	}
}

func TestBundledInstructionsPrescribeNoMakeCommand(t *testing.T) {
	bundle := filepath.Join("..", "sharkdata", "default_data")
	for _, root := range []string{"prompts", "skills", "agents"} {
		require.NoError(t, filepath.WalkDir(filepath.Join(bundle, root), func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".md") {
				return err
			}
			rel, relErr := filepath.Rel(bundle, path)
			require.NoError(t, relErr)
			content, readErr := os.ReadFile(path)
			require.NoError(t, readErr)
			fence := ""
			for _, line := range strings.Split(string(content), "\n") {
				var toggled bool
				if fence, toggled = nextFenceState(fence, line); toggled {
					continue
				}
				require.False(t, prescribesMakeCommand(filepath.ToSlash(rel), line, fence != ""), "%s prescribes a make command: %q", rel, line)
			}
			return nil
		}))
	}
}

func TestPrescribesMakeCommand_Cases(t *testing.T) {
	const prompt = "prompts/bug/development.md"
	const scaffold = "skills/research/workflows/brownfield-analysis.md"
	cases := []struct {
		name, rel, line string
		inFence, want   bool
	}{
		{"indented fenced command", prompt, "  make check-file-length BASELINE=main", true, true},
		{"env-prefixed fenced", prompt, "BASELINE=main make check-file-length", true, true},
		{"env-prefixed inline", prompt, "Run `CGO_ENABLED=0 make test`.", false, true},
		{"piped fenced", prompt, "cmd | make lint", true, true},
		{"piped inline", prompt, "Run `echo ok | make test`.", false, true},
		{"backticked command", prompt, "Run `make fmt` before commit.", false, true},
		{"chained and", prompt, "fmt && make lint", false, true},
		{"chained or", prompt, "check || make test", false, true},
		{"chained semicolon flag", prompt, "cd backend; make -C backend test", false, true},
		{"prose run make", prompt, "Then run make test before finishing.", false, true},
		{"english prose make", prompt, "make an item important.", false, false},
		{"non-scaffold e.g. cannot bypass", prompt, "| Format | {e.g. `make fmt`} | before commit |", false, true},
		{"scaffold placeholder", scaffold, "| Format | {e.g. `make fmt` / `gofmt -w .`} | before commit |", false, false},
		{"full-suite placeholder", scaffold, "| Full suite | {the full gate, e.g. `make fmt && make lint && make test`} | before finishing |", false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, prescribesMakeCommand(tc.rel, tc.line, tc.inFence))
		})
	}
	fence, toggled := nextFenceState("", "~~~bash")
	require.True(t, toggled)
	require.Equal(t, "~~~", fence)
	fence, toggled = nextFenceState(fence, "```")
	require.False(t, toggled)
	require.Equal(t, "~~~", fence)
	fence, toggled = nextFenceState(fence, "~~~")
	require.True(t, toggled)
	require.Empty(t, fence)
}
