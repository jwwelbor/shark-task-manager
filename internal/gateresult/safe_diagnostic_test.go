package gateresult_test

import (
	"encoding/json"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/workercontrol"
	"github.com/stretchr/testify/require"
)

func TestSafeDiagnosticSatisfiesBothGateSummaryReaders(t *testing.T) {
	for _, marker := range []string{"api_key", "system prompt", "user prompt", "assistant:", "password =", "authorization :", "bearer "} {
		t.Run(marker, func(t *testing.T) {
			text := gateresult.SafeDiagnostic("changed_path_hex=6170695f6b65792e676f\n" + marker + ".go: 501 lines")
			require.Contains(t, text, "changed_path_hex=6170695f6b65792e676f")
			result, err := json.Marshal(map[string]any{"schema_version": 1, "summary": text})
			require.NoError(t, err)
			_, err = gateresult.Decode(result)
			require.NoError(t, err)
			envelope, err := json.Marshal(map[string]any{"kind": "final", "recommended_outcome": "fail", "evidence": []any{map[string]string{"kind": "deterministic_check", "pointer": "go-file-length-500", "summary": text}}, "gate_result": json.RawMessage(result)})
			require.NoError(t, err)
			_, err = workercontrol.Decode(envelope)
			require.NoError(t, err)
		})
	}
}
