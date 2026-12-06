package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/filelength"
)

func TestLogicalLineCount(t *testing.T) {
	cases := []struct {
		name string
		data string
		want int
	}{
		{"empty", "", 0},
		{"fragment", "a", 1},
		{"terminated", "a\n", 1},
		{"two fragments", "a\nb", 2},
		{"two terminated", "a\nb\n", 2},
		{"crlf", "a\r\n", 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := logicalLineCount([]byte(tc.data)); got != tc.want {
				t.Fatalf("logicalLineCount(%q) = %d, want %d", tc.data, got, tc.want)
			}
		})
	}
}

func TestChangedPathsAreEncodedWithoutDelimiterAmbiguity(t *testing.T) {
	var output bytes.Buffer
	writeChangedPaths(&output, []string{"legacy file.go", "tab\tname.go"})
	want := "changed_path_hex=6c65676163792066696c652e676f\nchanged_path_hex=746162096e616d652e676f\n"
	if output.String() != want {
		t.Fatalf("encoded changed paths = %q, want %q", output.String(), want)
	}
}

func TestBaselineRelativeLimitPartitions(t *testing.T) {
	cases := []struct {
		name           string
		old, candidate int
		fail           bool
	}{
		{"498 to 508", 498, 508, true},
		{"499 to 500", 499, 500, false},
		{"500 to 501", 500, 501, true},
		{"501 to 502", 501, 502, true},
		{"503 to 502", 503, 502, false},
		{"changed but same legacy size", 501, 501, false},
		{"new 500 lines", 0, 500, false},
		{"new 501 lines", 0, 501, true},
		{"empty file", 0, 0, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := exceedsLimit(tc.old, tc.candidate); got != tc.fail {
				t.Fatalf("exceedsLimit(%d, %d) = %v, want %v", tc.old, tc.candidate, got, tc.fail)
			}
		})
	}
}

func TestCheckUsesBaselineAndCandidateBlobs(t *testing.T) {
	dir := initGitRepo(t)
	base := strings.Repeat("line\n", 501)
	writeTestFile(t, dir, "legacy file.go", base)
	gitTest(t, dir, "add", "--", ".")
	gitTest(t, dir, "commit", "-qm", "baseline")
	baseline := gitTest(t, dir, "rev-parse", "HEAD")
	writeTestFile(t, dir, "legacy file.go", strings.Repeat("line\n", 502))
	gitTest(t, dir, "add", "--", ".")
	gitTest(t, dir, "commit", "-qm", "growth")
	candidate := gitTest(t, dir, "rev-parse", "HEAD")

	out, err := runChecker(t, dir, baseline, candidate)
	if err == nil || !strings.Contains(string(out), "baseline 501 lines, candidate 502 lines") {
		t.Fatalf("expected baseline-relative violation, err=%v output=%s", err, out)
	}
}

func TestTC002CheckRenameDeleteLegacyNewAndEmptyDiff(t *testing.T) {
	dir := initGitRepo(t)
	writeTestFile(t, dir, "legacy.go", strings.Repeat("old\n", 501))
	writeTestFile(t, dir, "delete-me.go", strings.Repeat("old\n", 501))
	writeTestFile(t, dir, "rename source.go", strings.Repeat("old\n", 501))
	gitTest(t, dir, "add", "--", ".")
	gitTest(t, dir, "commit", "-qm", "baseline")
	baseline := gitTest(t, dir, "rev-parse", "HEAD")

	writeTestFile(t, dir, "legacy.go", strings.Repeat("new\n", 500))
	if err := os.Remove(filepath.Join(dir, "delete-me.go")); err != nil {
		t.Fatal(err)
	}
	gitTest(t, dir, "mv", "--", "rename source.go", "renamed destination.go")
	gitTest(t, dir, "add", "--", ".")
	gitTest(t, dir, "commit", "-qm", "shrink delete rename")
	pass := gitTest(t, dir, "rev-parse", "HEAD")
	if out, err := runChecker(t, dir, baseline, pass); err != nil {
		t.Fatalf("legacy shrink, delete, and unchanged rename should pass: %v: %s", err, out)
	}
	if out, err := runChecker(t, dir, pass, pass); err != nil {
		t.Fatalf("empty diff should pass: %v: %s", err, out)
	}

	writeTestFile(t, dir, "renamed destination.go", strings.Repeat("new\n", 502))
	gitTest(t, dir, "add", "--", ".")
	gitTest(t, dir, "commit", "-qm", "grow renamed file")
	failed := gitTest(t, dir, "rev-parse", "HEAD")
	if out, err := runChecker(t, dir, pass, failed); err == nil || !strings.Contains(string(out), "baseline 501 lines, candidate 502 lines") {
		t.Fatalf("growing rename must compare source blob: err=%v output=%s", err, out)
	}

	writeTestFile(t, dir, "new file.go", strings.Repeat("new\n", 501))
	gitTest(t, dir, "add", "--", ".")
	gitTest(t, dir, "commit", "-qm", "add oversized file")
	newHead := gitTest(t, dir, "rev-parse", "HEAD")
	if out, err := runChecker(t, dir, failed, newHead); err == nil || !strings.Contains(string(out), "baseline 0 lines, candidate 501 lines") {
		t.Fatalf("new oversized path must fail: err=%v output=%s", err, out)
	}
}

func TestTC002CheckSubstantiallyRewrittenShrinkingRename(t *testing.T) {
	dir := initGitRepo(t)
	shared := strings.Repeat("shared\n", 500)
	writeTestFile(t, dir, filepath.Join("old", "legacy.go"), shared+strings.Repeat("old\n", 600))
	gitTest(t, dir, "add", "--", ".")
	gitTest(t, dir, "commit", "-qm", "oversized baseline")
	baseline := gitTest(t, dir, "rev-parse", "HEAD")
	if err := os.MkdirAll(filepath.Join(dir, "new"), 0700); err != nil {
		t.Fatal(err)
	}
	gitTest(t, dir, "mv", "--", filepath.Join("old", "legacy.go"), filepath.Join("new", "refactored.go"))
	writeTestFile(t, dir, filepath.Join("new", "refactored.go"), shared+strings.Repeat("new\n", 100))
	gitTest(t, dir, "add", "--", ".")
	gitTest(t, dir, "commit", "-qm", "substantially rewritten shrinking rename")
	candidate := gitTest(t, dir, "rev-parse", "HEAD")
	if out, err := runChecker(t, dir, baseline, candidate); err != nil {
		t.Fatalf("shrinking oversized rename should compare to its source blob: %v: %s", err, out)
	}
}

func TestTC002CheckAmbiguousResidualGoRenamesFailClosed(t *testing.T) {
	dir := initGitRepo(t)
	writeTestFile(t, dir, "old-a.go", strings.Repeat("old-a\n", 501))
	writeTestFile(t, dir, "old-b.go", strings.Repeat("old-b\n", 501))
	gitTest(t, dir, "add", "--", ".")
	gitTest(t, dir, "commit", "-qm", "ambiguous rename baseline")
	baseline := gitTest(t, dir, "rev-parse", "HEAD")
	if err := os.Remove(filepath.Join(dir, "old-a.go")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "old-b.go")); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, dir, "new-a.go", strings.Repeat("new-a\n", 501))
	writeTestFile(t, dir, "new-b.go", strings.Repeat("new-b\n", 501))
	gitTest(t, dir, "add", "--", ".")
	gitTest(t, dir, "commit", "-qm", "ambiguous rename candidate")
	candidate := gitTest(t, dir, "rev-parse", "HEAD")
	if out, err := runChecker(t, dir, baseline, candidate); err == nil || !strings.Contains(string(out), "candidate 501 lines") {
		t.Fatalf("ambiguous additions must fail closed as new files: %v: %s", err, out)
	}
}

func TestTC005CheckRejectsInvalidReferencesAndUnsafeDiffRecords(t *testing.T) {
	dir := initGitRepo(t)
	writeTestFile(t, dir, "small.go", "ok\n")
	gitTest(t, dir, "add", "--", ".")
	gitTest(t, dir, "commit", "-qm", "baseline")
	valid := gitTest(t, dir, "rev-parse", "HEAD")
	if out, err := runChecker(t, dir, "missing-baseline", valid); err == nil || !strings.Contains(string(out), "invalid baseline reference") {
		t.Fatalf("invalid baseline must be named: err=%v output=%s", err, out)
	}
	if out, err := runChecker(t, dir, valid, "missing-candidate"); err == nil || !strings.Contains(string(out), "invalid candidate reference") {
		t.Fatalf("invalid candidate must be named: err=%v output=%s", err, out)
	}
	if _, err := parseRawDiff([]byte(":100644 100644 abc def R100\x00source\x00")); err == nil {
		t.Fatal("incomplete rename record accepted")
	}
	if _, err := parseRawDiff([]byte(":000000 100644 000 123 A\x00../outside\x00")); err == nil {
		t.Fatal("path escaping repository accepted")
	}
	if _, err := parseRawDiff([]byte(":000000 100644 000 123 A\x00x\x00trailing")); err == nil {
		t.Fatal("malformed trailing NUL record accepted")
	}
}

func TestTC003CheckTreatsAdversarialFilenameLiterally(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("filename is not representable on Windows")
	}
	dir := initGitRepo(t)
	writeTestFile(t, dir, "base.go", "ok\n")
	gitTest(t, dir, "add", "--", ".")
	gitTest(t, dir, "commit", "-qm", "baseline")
	baseline := gitTest(t, dir, "rev-parse", "HEAD")
	name := ":(glob) -semi;colon\nwith\ttab.go"
	writeTestFile(t, dir, name, strings.Repeat("bad\n", 501))
	gitTest(t, dir, "add", "--", ":(literal)"+name)
	gitTest(t, dir, "commit", "-qm", "add adversarial filename")
	candidate := gitTest(t, dir, "rev-parse", "HEAD")
	out, err := runChecker(t, dir, baseline, candidate)
	if err == nil || !strings.Contains(string(out), strconv.Quote(name)) || !strings.Contains(string(out), "candidate 501 lines") {
		t.Fatalf("expected exact changed filename and count, err=%v output=%q", err, out)
	}
}

func TestTC001WorktreeCandidateIncludesIndexWorkingTreeAndUntrackedChanges(t *testing.T) {
	dir := initGitRepo(t)
	writeTestFile(t, dir, "staged.go", "before\n")
	writeTestFile(t, dir, "unstaged.go", "before\n")
	writeTestFile(t, dir, "deleted.go", strings.Repeat("legacy\n", 501))
	gitTest(t, dir, "add", "--", ".")
	gitTest(t, dir, "commit", "-qm", "baseline")
	baseline := gitTest(t, dir, "rev-parse", "HEAD")

	writeTestFile(t, dir, "staged.go", strings.Repeat("staged\n", 501))
	gitTest(t, dir, "add", "--", "staged.go")
	writeTestFile(t, dir, "unstaged.go", strings.Repeat("unstaged\n", 502))
	writeTestFile(t, dir, "untracked.go", strings.Repeat("new\n", 501))
	if err := os.Remove(filepath.Join(dir, "deleted.go")); err != nil {
		t.Fatal(err)
	}
	indexBefore := gitTest(t, dir, "write-tree")
	tree, err := filelength.CandidateTreeAt(context.Background(), dir, baseline)
	if err != nil {
		t.Fatal(err)
	}
	indexAfter := gitTest(t, dir, "write-tree")
	if indexAfter != indexBefore {
		t.Fatalf("temporary candidate generation changed the real index: before=%s after=%s", indexBefore, indexAfter)
	}

	cmd := exec.Command("git", "diff", "--name-only", "-z", baseline, tree)
	cmd.Dir = dir
	changedData, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	changed := strings.Split(strings.TrimSuffix(string(changedData), "\x00"), "\x00")
	for _, path := range []string{"deleted.go", "staged.go", "unstaged.go", "untracked.go"} {
		if !containsString(changed, path) {
			t.Errorf("worktree candidate omitted %q from %v", path, changed)
		}
	}
	indexBytes := readRealIndex(t, dir)
	out, err := runChecker(t, dir, baseline, "WORKTREE")
	assertRealIndexUnchanged(t, dir, indexBefore, indexBytes)
	if err == nil || !strings.Contains(string(out), "staged.go") || !strings.Contains(string(out), "candidate 501 lines") {
		t.Fatalf("staged candidate violation was not checked: err=%v output=%s", err, out)
	}
}

func TestCheckIgnoresNonGoArtifacts(t *testing.T) {
	dir := initGitRepo(t)
	writeTestFile(t, dir, "source.go", "package sample\n")
	gitTest(t, dir, "add", "--", ".")
	gitTest(t, dir, "commit", "-qm", "baseline")
	baseline := gitTest(t, dir, "rev-parse", "HEAD")
	writeTestFile(t, dir, "review.diff", strings.Repeat("diff line\n", 639))
	writeTestFile(t, dir, "notes.md", strings.Repeat("documentation\n", 639))
	if out, err := runChecker(t, dir, baseline, "WORKTREE"); err != nil {
		t.Fatalf("oversized non-Go artifact must not be checked: %v: %s", err, out)
	}
}

func TestCheckEnumeratesNestedChangedFiles(t *testing.T) {
	dir := initGitRepo(t)
	writeTestFile(t, dir, "baseline.go", "ok\n")
	gitTest(t, dir, "add", "--", ".")
	gitTest(t, dir, "commit", "-qm", "baseline")
	baseline := gitTest(t, dir, "rev-parse", "HEAD")
	writeTestFile(t, dir, filepath.Join("nested", "new.go"), strings.Repeat("line\n", 501))
	gitTest(t, dir, "add", "--", ".")
	gitTest(t, dir, "commit", "-qm", "add nested oversized file")
	candidate := gitTest(t, dir, "rev-parse", "HEAD")
	out, err := runChecker(t, dir, baseline, candidate)
	if err == nil || !strings.Contains(string(out), "nested/new.go") || !strings.Contains(string(out), "candidate 501 lines") {
		t.Fatalf("nested changed file was not checked: err=%v output=%s", err, out)
	}
}

func TestTC004CheckCountsUnterminatedFragmentAndFindsLastViolation(t *testing.T) {
	dir := initGitRepo(t)
	writeTestFile(t, dir, "baseline.go", "ok\n")
	gitTest(t, dir, "add", "--", ".")
	gitTest(t, dir, "commit", "-qm", "baseline")
	baseline := gitTest(t, dir, "rev-parse", "HEAD")
	writeTestFile(t, dir, "a-small.go", "small\n")
	writeTestFile(t, dir, "z-unterminated.go", strings.Repeat("line\n", 500)+"last")
	gitTest(t, dir, "add", "--", ".")
	gitTest(t, dir, "commit", "-qm", "add files")
	candidate := gitTest(t, dir, "rev-parse", "HEAD")
	out, err := runChecker(t, dir, baseline, candidate)
	if err == nil || !strings.Contains(string(out), "z-unterminated.go") || !strings.Contains(string(out), "candidate 501 lines") {
		t.Fatalf("last violation and unterminated fragment must be detected: err=%v output=%s", err, out)
	}
}

func TestTC001CheckReadsOnlyChangedBlobsInLargeRepository(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Git wrapper uses a POSIX shell")
	}
	dir := initGitRepo(t)
	baseline := createLargeBaseline(t, dir)
	candidate, allowedReads := commitTenChangedFiles(t, dir, baseline)
	shimDir, readLog := installGitReadLogger(t)
	start := time.Now()
	out, err := runCheckerWithEnvironment(t, dir, baseline, candidate,
		"PATH="+shimDir+string(os.PathListSeparator)+os.Getenv("PATH"), "GIT_BLOB_READ_LOG="+readLog)
	t.Logf("large fixture Make target elapsed: %s", time.Since(start))
	if err != nil {
		t.Fatalf("check failed: %v: %s", err, out)
	}
	assertReadOnlyChangedBlobs(t, readLog, allowedReads)
}

func createLargeBaseline(t *testing.T, dir string) string {
	legacy := strings.Repeat("oversized legacy line\n", 501)
	for i := 0; i < 990; i++ {
		name := filepath.Join("legacy", strconv.Itoa(i)+".go")
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(legacy), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 10; i++ {
		name := filepath.Join("changed", strconv.Itoa(i)+".go")
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte("before\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	gitTest(t, dir, "add", "--", ".")
	gitTest(t, dir, "commit", "-qm", "large baseline")
	return gitTest(t, dir, "rev-parse", "HEAD")
}

func commitTenChangedFiles(t *testing.T, dir, baseline string) (string, map[string]bool) {
	allowedReads := map[string]bool{}
	for i := 0; i < 10; i++ {
		name := filepath.ToSlash(filepath.Join("changed", strconv.Itoa(i)+".go"))
		allowedReads[gitTest(t, dir, "rev-parse", baseline+":"+name)] = true
		if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(name)), []byte("after!\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	gitTest(t, dir, "add", "--", ".")
	gitTest(t, dir, "commit", "-qm", "change ten files")
	candidate := gitTest(t, dir, "rev-parse", "HEAD")
	for i := 0; i < 10; i++ {
		name := filepath.ToSlash(filepath.Join("changed", strconv.Itoa(i)+".go"))
		allowedReads[gitTest(t, dir, "rev-parse", candidate+":"+name)] = true
	}
	return candidate, allowedReads
}

func installGitReadLogger(t *testing.T) (string, string) {
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	shimDir := t.TempDir()
	readLog := filepath.Join(shimDir, "blob-reads.log")
	shim := "#!/bin/sh\nif [ \"$1\" = cat-file ] && [ \"$2\" = blob ]; then printf '%s\\n' \"$3\" >> \"$GIT_BLOB_READ_LOG\"; fi\nexec " + strconv.Quote(realGit) + " \"$@\"\n"
	if err := os.WriteFile(filepath.Join(shimDir, "git"), []byte(shim), 0700); err != nil {
		t.Fatal(err)
	}
	return shimDir, readLog
}

func assertReadOnlyChangedBlobs(t *testing.T, readLog string, allowedReads map[string]bool) {
	t.Helper()
	data, err := os.ReadFile(readLog)
	if err != nil {
		t.Fatal(err)
	}
	reads := strings.Fields(string(data))
	if len(reads) != 20 {
		t.Fatalf("read %d blobs, want only 20 blobs for 10 changed files", len(reads))
	}
	for _, oid := range reads {
		if !allowedReads[oid] {
			t.Errorf("read untouched blob %s", oid)
		}
	}
}

func runChecker(t *testing.T, dir, baseline, candidate string) ([]byte, error) {
	t.Helper()
	return runCheckerWithEnvironment(t, dir, baseline, candidate)
}

func runCheckerWithEnvironment(t *testing.T, dir, baseline, candidate string, env ...string) ([]byte, error) {
	t.Helper()
	args := []string{"check-file-length", "BASELINE=" + baseline}
	if candidate != "WORKTREE" {
		args = append(args, "CANDIDATE="+candidate)
	}
	cmd := exec.Command("make", args...)
	cmd.Dir = dir
	cmd.Env = os.Environ()
	cmd.Env = append(cmd.Env, env...)
	return cmd.CombinedOutput()
}

func initGitRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	gitTest(t, dir, "init", "-q")
	gitTest(t, dir, "config", "user.email", "test@example.com")
	gitTest(t, dir, "config", "user.name", "Test")
	gitTest(t, dir, "config", "core.autocrlf", "false")
	copyCheckerFixture(t, dir)
	return dir
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func gitTest(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v: %s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

func writeTestFile(t *testing.T, dir, name, content string) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}
