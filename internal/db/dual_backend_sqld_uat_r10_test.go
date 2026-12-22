//go:build sqld

package db

import "testing"

func TestSQLD_UATGuard_R10_SameSecondCreateAndParkOrder(t *testing.T) {
	runR10SameSecondCreateAndParkOrderCheck(t, startEphemeralSQLD)
}

func TestSQLD_UATGuard_R10_TailGuardAndPartnerlessSameSecond(t *testing.T) {
	runR10TailGuardAndPartnerlessSameSecondCheck(t, startEphemeralSQLD)
}

func TestSQLD_UATGuard_R10_SweptSprintAndClaimMixedPrecision(t *testing.T) {
	runR10SweptSprintAndClaimMixedPrecisionCheck(t, startEphemeralSQLD)
}

func TestSQLD_UATGuard_R10_ExtraTableOldLikeConvergence(t *testing.T) {
	runR10ExtraTableOldLikeConvergenceCheck(t, startEphemeralSQLD)
}
