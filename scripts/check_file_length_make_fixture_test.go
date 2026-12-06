package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// copyCheckerFixture installs the real Make target and its actual Go dependencies.
func copyCheckerFixture(t *testing.T, dir string) {
	t.Helper()
	for _, name := range []string{"Makefile", "go.mod", "scripts/check_file_length.go", "internal/filelength/checker.go"} {
		data, err := os.ReadFile(filepath.Join("..", name))
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
}

func readRealIndex(t *testing.T, dir string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, ".git", "index"))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func assertRealIndexUnchanged(t *testing.T, dir, before string, indexBytes []byte) {
	t.Helper()
	if !bytes.Equal(indexBytes, readRealIndex(t, dir)) {
		t.Fatal("Make target changed real index bytes")
	}
	if after := gitTest(t, dir, "write-tree"); after != before {
		t.Fatalf("Make target changed real index: before=%s after=%s", before, after)
	}
}
