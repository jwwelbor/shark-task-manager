//go:build sqld

package db

import "testing"

func TestSQLD_UATGuard_R7_HistoricalSchemaParity(t *testing.T) {
	runR7HistoricalSchemaParityMatrix(t, startEphemeralSQLD)
}
