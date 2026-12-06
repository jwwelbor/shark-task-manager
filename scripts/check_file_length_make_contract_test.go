package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

func TestTC001MakeBoundaryPartitions(t *testing.T) {
	for _, ending := range []string{"\n", "\r\n"} {
		for _, tc := range []struct {
			old, next int
			fail      bool
		}{{498, 508, true}, {499, 500, false}, {500, 501, true}, {501, 502, true}, {503, 502, false}, {501, 501, false}, {0, 500, false}, {0, 501, true}, {0, 0, false}} {
			t.Run(fmt.Sprintf("%q_%d_%d", ending, tc.old, tc.next), func(t *testing.T) {
				dir := initGitRepo(t)
				if tc.old > 0 {
					writeTestFile(t, dir, "sample_test.go", strings.Repeat("old"+ending, tc.old))
				}
				gitTest(t, dir, "add", "--", ".")
				gitTest(t, dir, "commit", "-qm", "base")
				base := gitTest(t, dir, "rev-parse", "HEAD")
				writeTestFile(t, dir, "sample_test.go", strings.Repeat("new"+ending, tc.next))
				out, err := runChecker(t, dir, base, "WORKTREE")
				if (err != nil) != tc.fail {
					t.Fatalf("error=%v output=%s", err, out)
				}
				if tc.fail && (!strings.Contains(string(out), "sample_test.go") || !strings.Contains(string(out), fmt.Sprintf("baseline %d lines, candidate %d lines", tc.old, tc.next))) {
					t.Fatalf("wrong diagnostic: %s", out)
				}
			})
		}
	}
}

func TestTC005MakeRejectsNonAncestor(t *testing.T) {
	dir := initGitRepo(t)
	writeTestFile(t, dir, "a.go", "a\n")
	gitTest(t, dir, "add", "--", ".")
	gitTest(t, dir, "commit", "-qm", "root")
	root := gitTest(t, dir, "rev-parse", "HEAD")
	writeTestFile(t, dir, "a.go", "b\n")
	gitTest(t, dir, "commit", "-qam", "branch one")
	baseline := gitTest(t, dir, "rev-parse", "HEAD")
	gitTest(t, dir, "checkout", "--detach", root)
	writeTestFile(t, dir, "a.go", "c\n")
	gitTest(t, dir, "commit", "-qam", "branch two")
	candidate := gitTest(t, dir, "rev-parse", "HEAD")
	out, err := runChecker(t, dir, baseline, candidate)
	if err == nil || !strings.Contains(string(out), "baseline") {
		t.Fatalf("non-ancestor baseline accepted: err=%v output=%s", err, out)
	}
	out, err = runChecker(t, dir, baseline, "WORKTREE")
	if err == nil || !strings.Contains(string(out), "baseline") {
		t.Fatalf("non-ancestor worktree baseline accepted: err=%v output=%s", err, out)
	}
}

func TestTC005MakeCandidateResolution(t *testing.T) {
	dir := initGitRepo(t)
	writeTestFile(t, dir, "a.go", "a\n")
	gitTest(t, dir, "add", "--", ".")
	gitTest(t, dir, "commit", "-qm", "root")
	base := gitTest(t, dir, "rev-parse", "HEAD")
	out, err := runChecker(t, dir, base, strings.Repeat("f", len(base)))
	if err == nil || !strings.Contains(string(out), "invalid candidate reference") || strings.Contains(string(out), "check-file-length passed") {
		t.Fatalf("unresolvable candidate accepted: err=%v output=%s", err, out)
	}
}

func TestTC004MakeLogicalFragments(t *testing.T) {
	for _, tc := range []struct {
		suffix string
		extra  int
	}{{"", 0}, {"a", 1}, {"a\n", 1}, {"a\nb", 2}, {"a\nb\n", 2}} {
		t.Run(fmt.Sprintf("%q", tc.suffix), func(t *testing.T) {
			dir := initGitRepo(t)
			gitTest(t, dir, "add", "--", ".")
			gitTest(t, dir, "commit", "-qm", "base")
			base := gitTest(t, dir, "rev-parse", "HEAD")
			writeTestFile(t, dir, "fragments.go", strings.Repeat("line\n", 500)+tc.suffix)
			out, err := runChecker(t, dir, base, "WORKTREE")
			if tc.extra == 0 && err == nil {
				return
			}
			want := fmt.Sprintf("baseline 0 lines, candidate %d lines", 500+tc.extra)
			if err == nil || !strings.Contains(string(out), want) {
				t.Fatalf("err=%v output=%s want=%s", err, out, want)
			}
		})
	}
}

func TestTC003MakeUnusualNames(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "sentinel")
	if err := os.WriteFile(outside, []byte("unchanged"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name      string
		posixOnly bool
	}{
		{"space name.go", false}, {"tab\tname.go", true}, {"café.go", false},
		{":(glob)literal.go", true}, {"-leading.go", false}, {"line\nbreak.go", true}, {"semi;colon.go", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			skipWindowsFilename(t, tc.posixOnly)
			name := tc.name
			dir := initGitRepo(t)
			gitTest(t, dir, "add", "--", ".")
			gitTest(t, dir, "commit", "-qm", "base")
			base := gitTest(t, dir, "rev-parse", "HEAD")
			writeTestFile(t, dir, name, strings.Repeat("safe\n", 500))
			out, err := runChecker(t, dir, base, "WORKTREE")
			if err != nil {
				t.Fatalf("legal path rejected: %v: %s", err, out)
			}
			writeTestFile(t, dir, name, strings.Repeat("bad\n", 501))
			out, err = runChecker(t, dir, base, "WORKTREE")
			if err == nil || !strings.Contains(string(out), strconv.Quote(name)) || !strings.Contains(string(out), "changed_files=1") {
				t.Fatalf("incorrect path handling: %v: %s", err, out)
			}
			data, err := os.ReadFile(outside)
			if err != nil || string(data) != "unchanged" {
				t.Fatalf("outside sentinel changed: %v", err)
			}
		})
	}
}

func TestTC002MakeCopyIsNew(t *testing.T) {
	dir := initGitRepo(t)
	content := strings.Repeat("legacy\n", 501)
	writeTestFile(t, dir, "legacy.go", content)
	gitTest(t, dir, "add", "--", ".")
	gitTest(t, dir, "commit", "-qm", "base")
	base := gitTest(t, dir, "rev-parse", "HEAD")
	writeTestFile(t, dir, "copy.go", content)
	out, err := runChecker(t, dir, base, "WORKTREE")
	if err == nil || !strings.Contains(string(out), "copy.go") || !strings.Contains(string(out), "baseline 0 lines, candidate 501 lines") {
		t.Fatalf("copied file inherited legacy allowance: %v: %s", err, out)
	}
}

func TestTC005MakeMissingBaseline(t *testing.T) {
	dir := initGitRepo(t)
	gitTest(t, dir, "add", "--", ".")
	gitTest(t, dir, "commit", "-qm", "base")
	out, err := runChecker(t, dir, "", "WORKTREE")
	if err == nil || !strings.Contains(string(out), "BASELINE is required") {
		t.Fatalf("missing baseline: %v: %s", err, out)
	}
}

func TestTC002MakeGrowingRename(t *testing.T) {
	dir := initGitRepo(t)
	content := strings.Repeat("shared legacy line\n", 501)
	writeTestFile(t, dir, "old name.go", content)
	gitTest(t, dir, "add", "--", ".")
	gitTest(t, dir, "commit", "-qm", "base")
	base := gitTest(t, dir, "rev-parse", "HEAD")
	gitTest(t, dir, "mv", "--", "old name.go", "new name.go")
	writeTestFile(t, dir, "new name.go", content+"growth\n")
	out, err := runChecker(t, dir, base, "WORKTREE")
	if err == nil || !strings.Contains(string(out), "new name.go") || !strings.Contains(string(out), "baseline 501 lines, candidate 502 lines") {
		t.Fatalf("growing rename was not checked against source: %v: %s", err, out)
	}
}

func TestTC001MakeWorktreeAllChangeKinds(t *testing.T) {
	dir := initGitRepo(t)
	for _, name := range []string{"staged.go", "unstaged.go", "deleted.go"} {
		writeTestFile(t, dir, name, "base\n")
	}
	writeTestFile(t, dir, "deleted.go", strings.Repeat("legacy\n", 501))
	gitTest(t, dir, "add", "--", ".")
	gitTest(t, dir, "commit", "-qm", "base")
	base := gitTest(t, dir, "rev-parse", "HEAD")
	writeTestFile(t, dir, "staged.go", "staged\n")
	gitTest(t, dir, "add", "--", "staged.go")
	writeTestFile(t, dir, "unstaged.go", "unstaged\n")
	writeTestFile(t, dir, "untracked.go", "untracked\n")
	if err := os.Remove(filepath.Join(dir, "deleted.go")); err != nil {
		t.Fatal(err)
	}
	before := readRealIndex(t, dir)
	out, err := runChecker(t, dir, base, "WORKTREE")
	if err != nil || !strings.Contains(string(out), "changed_files=4") {
		t.Fatalf("incomplete candidate: %v: %s", err, out)
	}
	for _, name := range []string{"staged.go", "unstaged.go", "untracked.go"} {
		if !strings.Contains(string(out), fmt.Sprintf("changed_path_hex=%x", name)) {
			t.Errorf("missing %q: %s", name, out)
		}
	}
	if !bytes.Equal(before, readRealIndex(t, dir)) {
		t.Fatal("target changed index")
	}
}

func skipWindowsFilename(t *testing.T, posixOnly bool) {
	t.Helper()
	if posixOnly && runtime.GOOS == "windows" {
		t.Skip("filename is not representable on Windows")
	}
}
