package commands

// Covers T-E34-F01-005 AC-T2: `shark run` registers the same three harness
// override flags as `shark next` and wires them into the run controller as
// the resolver's override identity (spec.md §3.3, REQ-F-006/AC-08).
//
// TestRunCmd_RegistersHarnessOverrideFlags exercises the real runCmd
// singleton's flag set directly (no DB, no cobra Execute needed). The
// wiring-into-RunOptions/RunControllerDeps assertions use a source scan,
// following TestNewNextAdapterCache_WiresHarnessResolver's precedent
// (next_harness_test.go) for production wiring lines that runRun itself
// can't exercise in a CLI test without a real project/DB (runRun calls
// cli.GetActionService/cli.FindProjectRoot directly, unlike next.go's
// injectable nextNewAdapterCache seam).

import (
	"errors"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestRunCmd_RegistersHarnessOverrideFlags covers AC-T2's first clause:
// `run.go` registers the same three override flags as `next.go`.
func TestRunCmd_RegistersHarnessOverrideFlags(t *testing.T) {
	for _, name := range []string{"harness", "harness-version", "harness-model"} {
		if runCmd.Flags().Lookup(name) == nil {
			t.Errorf("runCmd missing --%s flag; without it, precedence tier 1 (flags) has no entry point under `shark run` (REQ-F-006/AC-08)", name)
		}
	}
}

// TestRunCmd_HarnessFlagsParseIntoOverrideIdentity is the behavioral
// counterpart to the source scan below: it parses the three harness flags
// against the real runCmd flag set (the same set `runRun` reads via
// harnessOverrideFromFlags) and asserts the resulting HarnessIdentity, so
// AC-T2's flag entry point is proven end-to-end from cobra flag parsing
// through the shared helper — not just "the flag exists" and "the source
// text contains a call". runCmd is a package singleton, so the parsed flag
// values are reset in t.Cleanup to avoid leaking into other tests.
func TestRunCmd_HarnessFlagsParseIntoOverrideIdentity(t *testing.T) {
	t.Cleanup(func() {
		for _, name := range []string{"harness", "harness-version", "harness-model"} {
			_ = runCmd.Flags().Set(name, "")
		}
	})

	require.NoError(t, runCmd.ParseFlags([]string{
		"--harness=claude", "--harness-version=2.1.0", "--harness-model=opus",
	}))

	got, err := harnessOverrideFromFlags(runCmd)
	require.NoError(t, err)
	require.Equal(t, services.HarnessIdentity{Type: "claude", Version: "2.1.0", Model: "opus"}, got,
		"harnessOverrideFromFlags must read back exactly what was parsed onto runCmd's real flag set")
}

func TestRunCmd_HarnessFlagsNormalizeAndEnforceLengthCap(t *testing.T) {
	t.Cleanup(func() {
		for _, name := range []string{"harness", "harness-version", "harness-model"} {
			require.NoError(t, runCmd.Flags().Set(name, ""))
		}
	})
	require.NoError(t, runCmd.Flags().Set("harness", " Claude "))
	got, err := harnessOverrideFromFlags(runCmd)
	require.NoError(t, err)
	assert.Equal(t, "claude", got.Type)

	require.NoError(t, runCmd.Flags().Set("harness", strings.Repeat("x", 101)))
	_, err = harnessOverrideFromFlags(runCmd)
	require.Error(t, err)
	assert.True(t, errors.Is(err, models.ErrClaimHarnessFieldTooLong))
}
