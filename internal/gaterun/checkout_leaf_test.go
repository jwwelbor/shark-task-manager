package gaterun

import (
	"os"
	"path/filepath"
	"testing"
)

func TestB119CheckoutLockRejectsSymlinkLeaf(t *testing.T) {
	dir := newRunDir(t)
	target := filepath.Join(t.TempDir(), "outside")
	const content = "preserve"
	if err := os.WriteFile(target, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(dir, "registration.lock")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	file, err := openCheckoutLockFile(dir, "registration.lock")
	if err == nil {
		_ = file.Close()
		t.Fatal("symlink lock accepted")
	}
	got, err := os.ReadFile(target)
	if err != nil || string(got) != content {
		t.Fatalf("target changed: %q, %v", got, err)
	}
}
