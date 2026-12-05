package checkout

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestB119MarkerReadPreservesCause(t *testing.T) {
	_, wt := repoWithWorktree(t)
	binding, err := Bind(context.Background(), wt)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(binding.GitDir, markerName)); err != nil {
		t.Fatal(err)
	}
	_, err = binding.Open(context.Background())
	if !errors.Is(err, ErrMismatch) || !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("want mismatch and missing marker cause, got %v", err)
	}
}

func TestB119RelocatedMarkerReadPreservesCause(t *testing.T) {
	_, wt := repoWithWorktree(t)
	binding, err := Bind(context.Background(), wt)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(binding.GitDir, markerName)); err != nil {
		t.Fatal(err)
	}
	err = binding.VerifyRelocatedWorktree(context.Background(), wt, wt)
	if !errors.Is(err, ErrMismatch) || !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("want mismatch and missing marker cause, got %v", err)
	}
}
