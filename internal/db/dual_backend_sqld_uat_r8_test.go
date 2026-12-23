//go:build sqld

package db

import "testing"

func TestSQLD_UATGuard_R8_GeneratedColumnsFailClosed(t *testing.T) {
	runR8GeneratedColumnsMatrix(t, startEphemeralSQLD)
}

func TestSQLD_UATGuard_R8_WarmMissingOrCorruptedTables(t *testing.T) {
	runR8WarmMissingOrCorruptedMatrix(t, startEphemeralSQLD)
}
