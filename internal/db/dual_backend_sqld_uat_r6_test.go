//go:build sqld

package db

import "testing"

func TestSQLD_UATGuard_R6_LegacyDocumentIntegrity(t *testing.T) {
	runR6LegacyDocMatrix(t, startEphemeralSQLD)
}
