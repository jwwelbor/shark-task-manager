package contracts

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestTC002UnknownScopeClearsOnlyAfterBoundedFullFreshReview(t *testing.T) {
	t.Parallel()
	for _, mode := range tc002CaptureModes {
		for _, complete := range []bool{false, true} {
			name := mode + "/no-cross-file-proof"
			if complete {
				name = mode + "/complete-fresh"
			}
			t.Run(name, func(t *testing.T) {
				tc002RunUnknownClearance(t, mode, complete)
			})
		}
	}
}

// Recovery must not depend on how the operator captured the candidate.
var tc002CaptureModes = []string{"explicit", "implicit"}

func tc002NewLifecycle(t *testing.T, mode string) *tc004Lifecycle {
	t.Helper()
	x := tc004NewLifecycle(t)
	if mode == "implicit" {
		x.paths = ""
	}
	return x
}

func tc002RunUnknownClearance(t *testing.T, mode string, complete bool) {
	t.Helper()
	x := tc002NewLifecycle(t, mode)
	tc002InstallUnknownResult(t, x)
	_, _ = x.run(t, "seed", "fail", nil)
	x.develop(t, "unknown-dev")
	tc002InstallFreshReviewer(t, x, complete)
	require.NoError(t, os.WriteFile(filepath.Join(x.f.project, "candidate.go"), []byte("package p\n// fresh baseline\n"), 0600))
	fresh, coverage := x.run(t, "fresh", "pass", nil)
	x.qaFailure(t, "fresh-qa")
	x.develop(t, "fresh-dev")
	require.NoError(t, os.WriteFile(filepath.Join(x.f.project, "candidate.go"), []byte("package p\n// successor\n"), 0600))
	proposal := x.unitManifest(t, fresh, coverage, "other.go")
	_, _ = x.run(t, "successor", "pass", proposal)
	disposition, reason := "fresh", "unknown finding scope in review history"
	if complete {
		disposition, reason = "carried", ""
	}
	tc002AssertPreviewUnit(t, x.rounds["successor"].preview, "other.go", disposition, reason)
	tc002ApplyQA(t, x, "successor", "pass", "unknown-qa")
}

func tc002InstallUnknownResult(t *testing.T, x *tc004Lifecycle) {
	t.Helper()
	old := "'gate_result':{'schema_version':1,'summary':'checked'}"
	replacement := "'gate_result':{'schema_version':1,'summary':'checked','findings':[{'severity':'blocker','class_key':'unknown','class_statement':'unknown scope','fingerprint':'unknown','disposition':'open'}]}"
	provider := strings.Replace(tc004Provider, old, replacement, 1)
	require.NotEqual(t, tc004Provider, provider)
	require.NoError(t, os.WriteFile(filepath.Join(x.tools, "codex"), []byte(provider), 0700))
}

func tc002InstallFreshReviewer(t *testing.T, x *tc004Lifecycle, complete bool) {
	t.Helper()
	provider := tc004Provider
	if complete {
		provider = strings.Replace(provider, "encode=lambda value", "for angle in angles.values(): angle['cross_file_fresh']=True\nencode=lambda value", 1)
	}
	require.NoError(t, os.WriteFile(filepath.Join(x.tools, "codex"), []byte(provider), 0700))
}

func TestTC002UnknownResetDoesNotAuthorizeUnselectedInputs(t *testing.T) {
	t.Parallel()
	// Implicit capture selects only changed files, so an unchanged input stays unselected.
	for _, tc := range []struct {
		name, mode string
		selected   bool
	}{{"unselected", "explicit", false}, {"selected", "explicit", true}, {"implicit-unchanged", "implicit", false}} {
		selected := tc.selected
		t.Run(tc.name, func(t *testing.T) {
			x := tc002NewLifecycle(t, tc.mode)
			tc002InstallUnknownResult(t, x)
			_, _ = x.run(t, "seed", "fail", nil)
			x.develop(t, "scope-dev")
			if selected {
				require.NoError(t, os.WriteFile(x.paths, []byte(`["candidate.go","other.go","impact.go","go.mod"]`), 0600))
			}
			tc002InstallScopedFreshReviewer(t, x)
			require.NoError(t, os.WriteFile(filepath.Join(x.f.project, "candidate.go"), []byte("package p\n// bounded baseline\n"), 0600))
			fresh, coverage := x.run(t, "fresh", "pass", nil)
			x.qaFailure(t, "scope-qa")
			x.develop(t, "scope-next-dev")
			require.NoError(t, os.WriteFile(filepath.Join(x.f.project, "candidate.go"), []byte("package p\n// next\n"), 0600))
			proposal := tc002UnitsWithInputs(t, x.unitManifest(t, fresh, coverage, "other.go"), []string{"go.mod"})
			_, _ = x.run(t, "successor", "pass", proposal)
			disposition, reason := "fresh", "scope"
			if selected {
				disposition, reason = "carried", ""
			}
			tc002AssertPreviewUnit(t, x.rounds["successor"].preview, "other.go", disposition, reason)
			tc002ApplyQA(t, x, "successor", "pass", "scope-final-qa")
		})
	}
}

func tc002InstallScopedFreshReviewer(t *testing.T, x *tc004Lifecycle) {
	t.Helper()
	prefix := "for angle in angles.values(): angle['reviewed_files']=list(angle['reviewed_files'])+['go.mod']; angle['cross_file_fresh']=True\nencode=lambda value"
	provider := strings.Replace(tc004Provider, "encode=lambda value", prefix, 1)
	require.NoError(t, os.WriteFile(filepath.Join(x.tools, "codex"), []byte(provider), 0700))
}
