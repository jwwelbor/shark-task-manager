package commands

import (
	"errors"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/stretchr/testify/require"
)

func TestB115TaskNextStatusPropagatesHoldSelectionError(t *testing.T) {
	for _, jsonMode := range []bool{false, true} {
		t.Run(map[bool]string{false: "text", true: "json"}[jsonMode], func(t *testing.T) {
			cause := &models.DependencyHoldSelectionError{Cause: errors.New("task blocked phase ambiguous: set primary: true")}
			svc := &b091Service{info: b091Info(b091TaskKey, "shipped", "development"), transErr: cause}
			out, err := b091RunTaskNext(t, jsonMode, svc, map[string]string{"status": "development"})
			var actual *models.DependencyHoldSelectionError
			require.ErrorAs(t, err, &actual)
			require.Contains(t, err.Error(), cause.Error())
			require.Len(t, svc.calls, 1)
			require.NotContains(t, out, `"transitioned": true`)
			require.NotContains(t, out, "Transitioned:")
		})
	}
}

func TestB115StatusAdvancePropagatesHoldSelectionError(t *testing.T) {
	cause := &models.DependencyHoldSelectionError{Cause: errors.New("task blocked phase ambiguous: set primary: true")}
	info := b091Info(b091TaskKey, "shipped", "development")
	info.Outcomes = map[string]string{"pass": "development"}
	svc := &b091Service{info: info, transErr: cause}
	b091Advance(t, svc)
	out, err := b091RunAdvance(t, map[string]string{"outcome": "pass"})
	var actual *models.DependencyHoldSelectionError
	require.ErrorAs(t, err, &actual)
	require.Contains(t, err.Error(), cause.Error())
	require.Len(t, svc.calls, 1)
	require.NotContains(t, out, "Transitioned:")
}
