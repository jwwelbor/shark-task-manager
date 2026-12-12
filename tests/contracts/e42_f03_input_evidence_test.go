package contracts

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestTC002DeclaredInputNeedsTreeEvidence(t *testing.T) {
	t.Parallel()
	for _, item := range []struct{ input, disposition, reason string }{
		{"absent-input.go", "fresh", "tree"},
		{"go.mod", "carried", ""},
	} {
		t.Run(item.input, func(t *testing.T) {
			x := tc004NewLifecycle(t)
			snippet := "for angle in angles.values(): angle['reviewed_files']=list(angle['reviewed_files'])+['absent-input.go','go.mod']\nfor name,units in preview['carry_units'].items():"
			provider := strings.Replace(tc004Provider, "for name,units in preview['carry_units'].items():", snippet, 1)
			require.NoError(t, os.WriteFile(filepath.Join(x.tools, "codex"), []byte(provider), 0700))
			first, coverage := x.run(t, "seed", "fail", nil)
			x.develop(t, "input-dev")
			require.NoError(t, os.WriteFile(filepath.Join(x.f.project, "candidate.go"), []byte("package p\n// successor\n"), 0600))
			proposal := tc002UnitsWithInputs(t, x.unitManifest(t, first, coverage, "other.go"), []string{item.input})
			if item.input == "absent-input.go" {
				tc002RejectStalePlanCarry(t, x, proposal, "tree entry")
				require.NoError(t, os.WriteFile(filepath.Join(x.tools, "codex"), []byte(provider), 0700))
			}
			_, _ = x.run(t, "successor", "pass", proposal)
			tc002AssertPreviewUnit(t, x.rounds["successor"].preview, "other.go", item.disposition, item.reason)
			tc002ApplyQA(t, x, "successor", "pass", "input-qa")
		})
	}
}
