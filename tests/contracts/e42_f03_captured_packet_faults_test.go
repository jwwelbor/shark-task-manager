package contracts

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/stretchr/testify/require"
)

func TestTC001CapturedMalformedV3ReviewRoutesWithoutCredit(t *testing.T) {
	t.Parallel()
	for _, fault := range []string{"missing-angle", "early-stop", "single-reviewer", "absent-version", "zero-version", "unknown-version", "candidate-swap", "plan-swap"} {
		t.Run(fault, func(t *testing.T) {
			x := tc004NewLifecycle(t)
			provider := tc003PreApplyPacketFaultProvider(fault)
			require.NoError(t, os.WriteFile(filepath.Join(x.tools, "codex"), []byte(provider), 0700))
			dir, _ := tc003RunDisposableReview(t, x)
			state, exists, err := gaterun.LoadOperationState(dir)
			require.NoError(t, err)
			require.True(t, exists)
			require.Equal(t, gaterun.PersistenceStateTransitioned, state.PersistenceState)
			require.Contains(t, string(x.f.shark("next", "B001")), `"development"`)
			_, exists, err = gaterun.ReadReviewCoverage(dir)
			require.NoError(t, err)
			require.False(t, exists, "invalid captured review cannot fund credit")
		})
	}
}

func tc003PreApplyPacketFaultProvider(fault string) string {
	setup := `assert root.resolve().is_relative_to(pathlib.Path(os.environ['TMPDIR']).resolve())
`
	var packet, report string
	switch fault {
	case "missing-angle":
		packet = "del angles['f']\n"
	case "absent-version":
		packet = "for angle in angles.values(): del angle['review_contract_version']\ndel decisions['review_contract_version']\n"
	case "zero-version", "unknown-version":
		version := "0"
		if fault == "unknown-version" {
			version = "99"
		}
		packet = "for angle in angles.values(): angle['review_contract_version']=" + version + "\ndecisions['review_contract_version']=" + version + "\n"
	case "candidate-swap":
		packet = "angles['a']['candidate_identity']={**identity,'commit':'a'*40}\n"
	case "plan-swap":
		packet = "decisions['candidate_identity']={**identity,'repair_plan_sha256':'a'*64}\n"
	case "early-stop":
		report = "report=report.replace(b'specialists_completed=6',b'specialists_completed=5',1)\n"
	case "single-reviewer":
		report = "report=report.replace(b'runner_mode=canonical-six-angle',b'runner_mode=adversarial-cli',1).replace(b'specialists_completed=6',b'specialists_completed=0',1)\n"
	}
	provider := strings.Replace(tc004Provider, "angle,decision=encode(angles),encode(decisions)", setup+packet+"angle,decision=encode(angles),encode(decisions)", 1)
	return strings.Replace(provider, "refs=[", report+"refs=[", 1)
}
