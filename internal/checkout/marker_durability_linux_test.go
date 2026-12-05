package checkout

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestB119MarkerDirectoryDurableForCreatorAndObserver(t *testing.T) {
	if path := os.Getenv("B119_MARKER_SYNC_DIR"); path != "" {
		root, err := os.OpenRoot(path)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = root.Close() }()
		if _, err := ensureMarker(root); err != nil {
			t.Fatal(err)
		}
		if _, err := ensureMarker(root); err != nil {
			t.Fatal(err)
		}
		return
	}
	strace, err := exec.LookPath("strace")
	if err != nil {
		t.Skip("strace unavailable")
	}
	dir := t.TempDir()
	cmd := exec.Command(strace, "-f", "-e", "trace=fsync", "-yy", os.Args[0], "-test.run=^TestB119MarkerDirectoryDurableForCreatorAndObserver$")
	cmd.Env = append(os.Environ(), "B119_MARKER_SYNC_DIR="+dir)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("trace marker publication: %v\n%s", err, out)
	}
	if count := countSuccessfulDirectorySyncs(string(out), dir); count < 2 {
		t.Fatalf("want directory fsync for creator and observer; got %d\n%s", count, out)
	}
}

// countSuccessfulDirectorySyncs handles strace's interleaved thread output,
// where a call may start on an unfinished line and finish on a later line.
func countSuccessfulDirectorySyncs(trace, dir string) int {
	pending := map[string]bool{}
	count := 0
	for _, line := range strings.Split(trace, "\n") {
		pid, body := traceThread(line)
		if strings.Contains(body, "fsync(") && strings.Contains(body, "<"+dir+">") {
			if strings.Contains(body, "<unfinished ...>") {
				pending[pid] = true
			} else if strings.HasSuffix(strings.TrimSpace(body), "= 0") {
				count++
			}
		} else if strings.Contains(body, "<... fsync resumed>") && pending[pid] {
			if strings.HasSuffix(strings.TrimSpace(body), "= 0") {
				count++
			}
			delete(pending, pid)
		}
	}
	return count
}

func traceThread(line string) (string, string) {
	if strings.HasPrefix(line, "[pid ") {
		if end := strings.Index(line, "] "); end >= 0 {
			return line[:end+1], line[end+2:]
		}
	}
	return "main", line
}

func TestB119CountsInterleavedSuccessfulDirectorySyncs(t *testing.T) {
	const trace = `[pid 10] fsync(7</tmp/target> <unfinished ...>
[pid 11] fsync(8</tmp/target>) = 0
[pid 12] fsync(9</tmp/target> <unfinished ...>
[pid 10] <... fsync resumed>) = 0
[pid 12] <... fsync resumed>) = -1 EIO (Input/output error)
[pid 11] fsync(9</tmp/other>) = 0
`
	if got := countSuccessfulDirectorySyncs(trace, "/tmp/target"); got != 2 {
		t.Fatalf("successful target syncs = %d, want 2", got)
	}
}
