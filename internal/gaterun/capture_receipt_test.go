package gaterun

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCaptureReceiptIsImmutableAndBound(t *testing.T) {
	dir, err := RunDir(t.TempDir(), "run")
	require.NoError(t, err)
	sha := strings.Repeat("a", 64)
	git := strings.Repeat("b", 40)
	receipt := CaptureReceipt{Version: 1, RunID: "run", EntityKey: "B001", EntityType: "bug", SessionID: "session", Gate: "code_review", SourceStatus: "code_review", SourceRoot: "/src", CandidateRoot: "/snapshot", SourceCommit: git, CandidateCommit: git, CandidateTree: git, Baseline: git, PlanDigest: sha, ScopeDigest: sha, PathsDigest: sha, IndexDigest: sha, InventoryDigest: sha}
	created, err := CreateCaptureReceipt(dir, receipt)
	require.NoError(t, err)
	require.True(t, created)
	got, exists, err := ReadCaptureReceipt(dir)
	require.NoError(t, err)
	require.True(t, exists)
	require.Equal(t, receipt, *got)
	_, err = CreateCaptureReceipt(dir, receipt)
	require.NoError(t, err)
	receipt.CandidateTree = strings.Repeat("c", 40)
	_, err = CreateCaptureReceipt(dir, receipt)
	require.Error(t, err)
}

func TestCapturePathsAreCreateOnce(t *testing.T) {
	dir, err := RunDir(t.TempDir(), "paths")
	require.NoError(t, err)
	data := []byte(`["src/a.go"]`)
	created, err := CreateCapturePaths(dir, data)
	require.NoError(t, err)
	require.True(t, created)
	got, exists, err := ReadCapturePaths(dir)
	require.NoError(t, err)
	require.True(t, exists)
	require.Equal(t, data, got)
	_, err = CreateCapturePaths(dir, []byte(`["src/b.go"]`))
	require.Error(t, err)
}
