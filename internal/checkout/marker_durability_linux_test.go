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
	if count := strings.Count(string(out), "<"+dir+">)"); count < 2 {
		t.Fatalf("want directory fsync for creator and observer; got %d\n%s", count, out)
	}
}
