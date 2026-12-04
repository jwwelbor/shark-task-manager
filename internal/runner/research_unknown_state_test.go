package runner

import (
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/stretchr/testify/require"
)

func TestB119UnknownPersistenceStateIsUncertain(t *testing.T) {
	identity := &gaterun.RunIdentity{RunID: "run", OperationDigest: "digest"}
	state := &gaterun.OperationState{RunID: "run", OperationDigest: "digest", PersistenceState: "unknown"}
	_, err := researchRunNeedsTransition(state, true, identity)
	require.Error(t, err)
}
