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

var (
	fencedMakeCommand = regexp.MustCompile(`(^[ \t]*|(?:&&|\|\||;|\|)[ \t]*)make[ \t]+(-[A-Za-z]|[a-z][a-z0-9_-]*)`)
	inlineMakeCommand = regexp.MustCompile("(`|(?:&&|\\|\\||;)[ \\t]*)make[ \\t]+(-[A-Za-z]|[a-z][a-z0-9_-]*)|\\brun[ \\t]+make[ \\t]+(-[A-Za-z]|[a-z][a-z0-9_-]*)")
)

func prescribesMakeCommand(line string, inFence bool) bool {
	if strings.Contains(line, "{e.g.") || strings.Contains(line, "{the full gate, e.g.") {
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

func TestBundledInstructionsPrescribeNoMakeCommand(t *testing.T) {
	bundle := filepath.Join("..", "sharkdata", "default_data")
	for _, root := range []string{"prompts", "skills", "agents"} {
		require.NoError(t, filepath.WalkDir(filepath.Join(bundle, root), func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".md") {
				return err
			}
			content, readErr := os.ReadFile(path)
			require.NoError(t, readErr)
			inFence := false
			for _, line := range strings.Split(string(content), "\n") {
				if strings.HasPrefix(strings.TrimLeft(line, " \t"), "```") {
					inFence = !inFence
					continue
				}
				require.False(t, prescribesMakeCommand(line, inFence), "%s prescribes a make command: %q", path, line)
			}
			return nil
		}))
	}
}

func TestPrescribesMakeCommand_Cases(t *testing.T) {
	cases := []struct {
		name    string
		line    string
		inFence bool
		want    bool
	}{
		{"indented fenced command", "  make check-file-length BASELINE=main", true, true},
		{"backticked command", "Run `make fmt` before commit.", false, true},
		{"chained and", "fmt && make lint", false, true},
		{"chained or", "check || make test", false, true},
		{"chained semicolon with flag", "cd backend; make -C backend test", false, true},
		{"prose run make", "Then run make test before finishing.", false, true},
		{"english prose make", "make an item important.", false, false},
		{"scaffold placeholder", "| Format | {e.g. `make fmt` / `gofmt -w .`} | before commit |", false, false},
		{"full-suite placeholder", "| Full suite | {the full gate, e.g. `make fmt && make lint && make test`} | before finishing |", false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, prescribesMakeCommand(tc.line, tc.inFence))
		})
	}
}
