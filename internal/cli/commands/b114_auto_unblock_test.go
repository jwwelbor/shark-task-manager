package commands

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestB114A1_NeutralAutoUnblockedLines(t *testing.T) {
	for _, tc := range []struct {
		name, message string
		output        string
	}{
		{"one", "Transitioned: alpha -> shipped (auto-unblocked: K2)", "ℹ Auto-unblocked 1 dependent task(s):\nℹ   - K2\n"},
		{"two", "Transitioned: alpha -> shipped (auto-unblocked: K2, K3)", "ℹ Auto-unblocked 2 dependent task(s):\nℹ   - K2\nℹ   - K3\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := &services.TransitionResult{ToStatus: "shipped", Transitioned: true, Message: tc.message}
			svc := &b091Service{info: b091Info(b091TaskKey, "alpha", "shipped"), result: result}
			out, err := b091RunTaskNext(t, false, svc, map[string]string{"status": "shipped"})
			require.NoError(t, err)
			assert.Equal(t, "✓ Transitioned: alpha -> shipped\n"+tc.output, strings.ReplaceAll(out, "\r\n", "\n"))
		})
	}
}

func TestB114A3_JSONPreservesKeysAndMessage(t *testing.T) {
	for _, tc := range []struct {
		name, message string
		keys          []string
	}{
		{"one", "Transitioned: alpha -> shipped (auto-unblocked: K2)", []string{"K2"}},
		{"two", "Transitioned: alpha -> shipped (auto-unblocked: K2, K3)", []string{"K2", "K3"}},
		{"none", "Transitioned: alpha -> shipped", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := &services.TransitionResult{ToStatus: "shipped", Transitioned: true, Message: tc.message}
			svc := &b091Service{info: b091Info(b091TaskKey, "alpha", "shipped"), result: result}
			out, err := b091RunTaskNext(t, true, svc, map[string]string{"status": "shipped"})
			require.NoError(t, err)
			var decoded map[string]json.RawMessage
			require.NoError(t, json.Unmarshal([]byte(out), &decoded))
			var message string
			require.NoError(t, json.Unmarshal(decoded["message"], &message))
			assert.Equal(t, tc.message, message)
			if tc.keys == nil {
				assert.NotContains(t, decoded, "auto_unblocked")
				return
			}
			var keys []string
			require.NoError(t, json.Unmarshal(decoded["auto_unblocked"], &keys))
			assert.Equal(t, tc.keys, keys)
		})
	}
}

func TestB114A2_EmptyAutoUnblockedIsSilent(t *testing.T) {
	result := &services.TransitionResult{ToStatus: "shipped", Transitioned: true, Message: "Transitioned: alpha -> shipped"}
	svc := &b091Service{info: b091Info(b091TaskKey, "alpha", "shipped"), result: result}
	out, err := b091RunTaskNext(t, false, svc, map[string]string{"status": "shipped"})
	require.NoError(t, err)
	assert.Equal(t, "✓ Transitioned: alpha -> shipped\n", strings.ReplaceAll(out, "\r\n", "\n"))
}
