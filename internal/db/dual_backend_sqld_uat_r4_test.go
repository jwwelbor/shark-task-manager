//go:build sqld

package db

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSQLD_UATGuard_R4_F1_DualWriteTail(t *testing.T) {
	for _, fast := range []bool{true, false} {
		name := "Always"
		if fast {
			name = "IfNeeded"
		}
		t.Run(name, func(t *testing.T) {
			d := startEphemeralSQLD(t)
			require.NoError(t, ApplySchemaAndMigrations(d))
			taskID := seedSQLDTask(t, d)
			checkR4DualWriteTail(t, d, taskID, fast)
		})
	}
}

func TestSQLD_UATGuard_R4_F2_ClaimAliasDedupAndCascade(t *testing.T) {
	checkR4AliasClaimCanonicalizationAndSiblings(t, startEphemeralSQLD(t))
}

func TestSQLD_UATGuard_R4_F5_SilentBackfill(t *testing.T) {
	checkR4SilentBackfill(t, startEphemeralSQLD(t))
}
