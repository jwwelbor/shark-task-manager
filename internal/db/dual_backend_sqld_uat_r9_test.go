//go:build sqld

package db

import "testing"

func TestSQLD_UATGuard_R9_SearchProjectionRefreshedAndAtomic(t *testing.T) {
	runR9SearchProjectionMatrix(t, startEphemeralSQLD, false)
}

func TestSQLD_UATGuard_R9_RetiredNotesDetectedByWarmHealth(t *testing.T) {
	runR9RetiredNotesWarmHealthMatrix(t, startEphemeralSQLD)
}
