package main

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/filelength"
)

func TestCheckAcceptsUppercaseFullCommitIDs(t *testing.T) {
	dir := initGitRepo(t)
	writeTestFile(t, dir, "small.go", "package small\n")
	gitTest(t, dir, "add", "--", ".")
	gitTest(t, dir, "commit", "-qm", "baseline")
	baseline := gitTest(t, dir, "rev-parse", "HEAD")
	upper := strings.ToUpper(baseline)
	mixed := strings.ToUpper(baseline[:len(baseline)/2]) + baseline[len(baseline)/2:]

	result, err := filelength.Run(context.Background(), dir, upper, mixed)
	if err != nil {
		t.Fatalf("uppercase/mixed-case full commit IDs should be accepted: %v", err)
	}
	if result.Baseline != baseline {
		t.Fatalf("baseline result=%q, want canonical lowercase %q", result.Baseline, baseline)
	}
}

func TestCheckDissimilarResidualAdditionIsNewFile(t *testing.T) {
	dir := initGitRepo(t)
	writeTestFile(t, dir, "legacy.go", strings.Repeat("package legacy\n", 600))
	gitTest(t, dir, "add", "--", ".")
	gitTest(t, dir, "commit", "-qm", "oversized legacy baseline")
	baseline := gitTest(t, dir, "rev-parse", "HEAD")
	if err := os.Remove(filepath.Join(dir, "legacy.go")); err != nil {
		t.Fatal(err)
	}
	var fresh strings.Builder
	for line := 0; line < 501; line++ {
		fresh.WriteString("fresh-content-line-")
		fresh.WriteString(strconv.Itoa(line))
		fresh.WriteByte('\n')
	}
	writeTestFile(t, dir, "unrelated.go", fresh.String())
	gitTest(t, dir, "add", "--", ".")
	gitTest(t, dir, "commit", "-qm", "unrelated oversized addition")
	candidate := gitTest(t, dir, "rev-parse", "HEAD")

	out, err := runChecker(t, dir, baseline, candidate)
	if err == nil || !strings.Contains(string(out), "baseline 0 lines, candidate 501 lines") {
		t.Fatalf("below-threshold unrelated addition must be checked as new: err=%v output=%s", err, out)
	}
}
