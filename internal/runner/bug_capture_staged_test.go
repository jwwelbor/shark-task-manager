package runner

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// stagedState is one index and ignore state of a selected name. An empty frozen
// content means the snapshot must not hold the file.
type stagedState struct {
	arrange        func(*testing.T, removalCapture)
	selected, file string
	frozen         string
	refused        string
}

// TC-007, TC-004: a snapshot holds what the user staged, whatever the ignore
// rules say, and never a plain ignored file.
func TestTC007CaptureIndexAndIgnoreStates(t *testing.T) {
	cases := map[string]stagedState{
		"force-added after a committed untrack": {selected: "docs/plan/plan.md", file: "docs/plan/plan.md", frozen: "again\n", arrange: func(t *testing.T, c removalCapture) {
			c.untrackAndIgnore(t, "docs/plan/plan.md")
			c.write(t, "docs/plan/plan.md", "again\n")
			c.git("add", "-f", "docs/plan/plan.md")
		}},
		"force-added under a selected ignored directory": {selected: "docs", file: "docs/plan/new.md", frozen: "new\n", arrange: forceAdd("docs/", "docs/plan/new.md")},
		"force-added under a selected directory":         {selected: "src", file: "src/x.log", frozen: "new\n", arrange: forceAdd("*.log", "src/x.log")},
		"force-added with a pathspec character":          {selected: "src", file: "src/[x].log", frozen: "new\n", arrange: forceAdd("*.log", "src/[x].log")},
		"intent-to-add under an ignore rule": {selected: "src", file: "src/x.log", frozen: "new\n", arrange: func(t *testing.T, c removalCapture) {
			c.write(t, "src/kept.go", "package src\n")
			c.ignoreTracked(t, "*.log")
			c.write(t, "src/x.log", "new\n")
			c.git("add", "-N", "-f", "src/x.log")
		}},
		"intent-to-add then removed":               {selected: "src", file: "src/x.log", arrange: intentThenRemove},
		"staged and not ignored":                   {selected: "src", file: "src/x.go", frozen: "new\n", arrange: forceAdd("*.log", "src/x.go")},
		"ignored and not staged":                   {selected: "src", file: "src/x.log", arrange: unstagedIgnored},
		"ignored and selected by name":             {selected: "src/x.log", file: "src/x.log", arrange: unstagedIgnored, refused: "ignored files are not staged"},
		"force-added then edited":                  {selected: "src", file: "src/x.log", arrange: forceAddThen("later\n"), refused: "divergent staged and worktree"},
		"force-added then removed":                 {selected: "src", file: "src/x.log", arrange: forceAddThen(""), refused: "divergent staged and worktree"},
		"staged untrack of a kept file":            {selected: "docs/plan/plan.md", arrange: stagedUntrack, refused: "divergent staged and worktree"},
		"staged untrack of a file left ignored":    {selected: "docs", arrange: stagedUntrackAndIgnore, refused: "divergent staged and worktree"},
		"staged replacement of a file by a folder": {selected: "docs", file: "docs/plan/plan.md/inner", frozen: "inner\n", arrange: fileToDirectory},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) { tc.check(t) })
	}
}

func forceAdd(rule, path string) func(*testing.T, removalCapture) {
	return func(t *testing.T, c removalCapture) {
		// A plain neighbour keeps the directory capturable, so a dropped file is silent.
		c.write(t, "src/kept.go", "package src\n")
		c.ignoreTracked(t, rule)
		c.write(t, path, "new\n")
		c.git("--literal-pathspecs", "add", "-f", path)
	}
}

// forceAddThen changes src/x.log after staging it; empty content removes it.
func forceAddThen(content string) func(*testing.T, removalCapture) {
	return func(t *testing.T, c removalCapture) {
		forceAdd("*.log", "src/x.log")(t, c)
		if content == "" {
			require.NoError(t, os.Remove(filepath.Join(c.root, "src/x.log")))
			return
		}
		c.write(t, "src/x.log", content)
	}
}

func unstagedIgnored(t *testing.T, c removalCapture) {
	c.write(t, "src/kept.go", "package src\n")
	c.ignoreTracked(t, "*.log")
	c.write(t, "src/x.log", "secret\n")
}

func intentThenRemove(t *testing.T, c removalCapture) {
	c.write(t, "src/kept.go", "package src\n")
	c.ignoreTracked(t, "*.log")
	c.write(t, "src/x.log", "new\n")
	c.git("add", "-N", "-f", "src/x.log")
	require.NoError(t, os.Remove(filepath.Join(c.root, "src/x.log")))
}

func stagedUntrack(_ *testing.T, c removalCapture) {
	c.git("rm", "-q", "--cached", "docs/plan/plan.md")
}

func stagedUntrackAndIgnore(t *testing.T, c removalCapture) {
	stagedUntrack(t, c)
	c.write(t, ".gitignore", "docs/\n")
}

func fileToDirectory(t *testing.T, c removalCapture) {
	c.git("rm", "-q", "docs/plan/plan.md")
	c.write(t, "docs/plan/plan.md/inner", "inner\n")
	c.git("add", "docs")
}

func (s stagedState) check(t *testing.T) {
	t.Helper()
	c := newRemovalCapture(t)
	s.arrange(t, c)
	c = c.selectPaths(t, `["`+s.selected+`"]`)
	if s.refused != "" {
		_, err := prepareParentReviewCapture(context.Background(), c.input)
		require.ErrorContains(t, err, s.refused)
		return
	}
	frozen := filepath.Join(c.capture(t).WorkingDir, s.file)
	if s.frozen == "" {
		require.NoFileExists(t, frozen)
		return
	}
	data, err := os.ReadFile(frozen)
	require.NoError(t, err)
	require.Equal(t, s.frozen, string(data))
}
