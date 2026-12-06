package main

import (
	"fmt"
	"strings"
	"testing"
)

func TestTC001FailureReportsEveryChangedGoPath(t *testing.T) {
	dir := initGitRepo(t)
	gitTest(t, dir, "add", "--", ".")
	gitTest(t, dir, "commit", "-qm", "base")
	base := gitTest(t, dir, "rev-parse", "HEAD")
	writeTestFile(t, dir, "a-oversized.go", strings.Repeat("large\n", 501))
	writeTestFile(t, dir, "z-small.go", "package small\n")
	out, err := runChecker(t, dir, base, "WORKTREE")
	if err == nil || !strings.Contains(string(out), "changed_files=2") {
		t.Fatalf("failure omitted complete count: %v: %s", err, out)
	}
	if !strings.Contains(string(out), `"a-oversized.go": baseline 0 lines, candidate 501 lines`) {
		t.Fatalf("first violation diagnostic missing: %s", out)
	}
	for _, name := range []string{"a-oversized.go", "z-small.go"} {
		if !strings.Contains(string(out), fmt.Sprintf("changed_path_hex=%x", name)) {
			t.Errorf("missing %s: %s", name, out)
		}
	}
}
