package contracts

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/stretchr/testify/require"
)

func TestTC001CapturedFailedPacketCreditVersionBoundary(t *testing.T) {
	t.Parallel()
	for _, version := range []int{2, 3} {
		t.Run(fmt.Sprintf("packet-v%d", version), func(t *testing.T) {
			x := tc004NewLifecycle(t)
			provider := strings.ReplaceAll(tc004Provider, "'review_contract_version':3", fmt.Sprintf("'review_contract_version':%d", version))
			require.NoError(t, os.WriteFile(filepath.Join(x.tools, "codex"), []byte(provider), 0700))
			result := filepath.Join(t.TempDir(), "result.json")
			preview := filepath.Join(t.TempDir(), "preview.json")
			tc004RunProvider(t, x.f, x.tools, x.skill, x.paths, "", result, "fail", preview)
			dir, receipt := tc004FindCapture(t, x.f.project)
			t.Cleanup(func() { tc004RemoveSnapshot(x.f.project, receipt.CandidateRoot) })
			state, exists, err := gaterun.LoadOperationState(dir)
			require.NoError(t, err)
			require.True(t, exists)
			require.Equal(t, gaterun.PersistenceStateTransitioned, state.PersistenceState)
			next := x.f.shark("next", "B001")
			require.Contains(t, string(next), `"development"`)
			coverage, exists, err := gaterun.ReadReviewCoverage(dir)
			require.NoError(t, err)
			require.Equal(t, version == 3, exists, "only a complete v3 failed packet earns a coverage receipt")
			if version == 3 {
				tc001V3ReceiptFundsSuccessor(t, x, receipt, coverage)
			}
		})
	}
}

func tc001V3ReceiptFundsSuccessor(t *testing.T, x *tc004Lifecycle, receipt *gaterun.CaptureReceipt, coverage *gaterun.ReviewCoverage) {
	t.Helper()
	x.runs = append(x.runs, receipt.RunID)
	x.develop(t, "v3-successor-dev")
	require.NoError(t, os.WriteFile(filepath.Join(x.f.project, "candidate.go"), []byte("package p\n// successor\n"), 0600))
	proposal := x.unitManifest(t, receipt, coverage, "other.go")
	_, _ = x.run(t, "v3-successor", "pass", proposal)
	require.Equal(t, 1, x.preview(t, "v3-successor").CarriedCount)
	tc002ApplyQA(t, x, "v3-successor", "pass", "v3-successor-qa")
}
