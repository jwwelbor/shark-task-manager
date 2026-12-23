package commands

import (
	"errors"
	"os"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A17: makeRunNextStatus (inventory rows P27 to P33).

func b091RunNext(t *testing.T, jsonMode bool, svc *b091Service, args ...string) (string, error) {
	t.Helper()
	cmd := makeNextStatusCmd("epic", func() nextStatusGetter { return svc })
	return b091Execute(t, jsonMode, cmd, args...)
}

func TestB091NextStatus_P27_P33_InputsReachService(t *testing.T) {
	svc := &b091Service{info: b091Info("E16", "alpha", "bravo", "charlie")}
	_, err := b091RunNext(t, false, svc, " e16 ", "--force", "--reason", "why", "--agent", "dev")
	require.NoError(t, err)
	assert.Equal(t, []string{"E16"}, svc.reads)
	assert.Equal(t, []b091Call{{Key: "E16", Target: "bravo", Opts: services.TransitionOptions{
		Force: true, Reason: "why", Agent: "dev",
	}}}, svc.calls)

	plain := &b091Service{info: b091Info("E16", "alpha", "bravo")}
	t.Setenv("SHARK_ACTOR", "env-actor")
	_, err = b091RunNext(t, false, plain, "E16")
	require.NoError(t, err)
	assert.Equal(t, []b091Call{{Key: "E16", Target: "bravo"}}, plain.calls, "no actor default")
}

func TestB091NextStatus_P28_TerminalBeforeTransitionCount(t *testing.T) {
	terminal := b091Info("E16", "omega", "alpha")
	terminal.IsTerminal = true
	cases := []struct {
		name string
		info *services.NextStatusInfo
		want string
	}{
		{"terminal", terminal, "Epic is in terminal status 'omega' - no transitions available"},
		{"no_transitions", b091Info("E16", "alpha"), "No valid transitions from status 'alpha'"},
	}
	for _, tc := range cases {
		for _, jsonMode := range []bool{false, true} {
			t.Run(tc.name, func(t *testing.T) {
				svc := &b091Service{info: tc.info}
				out, err := b091RunNext(t, jsonMode, svc, "E16", "--preview")
				require.NoError(t, err)
				assert.Contains(t, out, tc.want)
				assert.Empty(t, svc.calls)
			})
		}
	}
}

func TestB091NextStatus_P29_Preview(t *testing.T) {
	svc := &b091Service{info: b091Info("E16", "alpha", "bravo")}
	out, err := b091RunNext(t, true, svc, "E16", "--preview")
	require.NoError(t, err)
	assert.Contains(t, out, `"message": "Preview mode - no changes made"`)

	out, err = b091RunNext(t, false, svc, "E16", "--preview")
	require.NoError(t, err)
	for _, fragment := range []string{
		"Epic: E16", "Current status: alpha", "Available transitions:", "  1) bravo",
		"Use 'shark epic next-status E16' to transition",
	} {
		assert.Contains(t, out, fragment)
	}
	assert.Empty(t, svc.calls)
}

func TestB091NextStatus_P30_StatusFlag(t *testing.T) {
	svc := &b091Service{info: b091Info("E16", "alpha", "Bravo")}
	_, err := b091RunNext(t, false, svc, "E16", "--status", " BRAVO ")
	require.NoError(t, err)
	assert.Equal(t, []b091Call{{Key: "E16", Target: "Bravo"}}, svc.calls)

	rejected := &b091Service{info: b091Info("E16", "alpha", "bravo", "charlie")}
	out, err := b091RunNext(t, false, rejected, "E16", "--status", "delta")
	require.EqualError(t, err, "invalid transition")
	for _, fragment := range []string{"Valid transitions from current status:", "  - bravo", "  - charlie"} {
		assert.Contains(t, out, fragment)
	}
	assert.Empty(t, rejected.calls)

	forced := &b091Service{info: b091Info("E16", "alpha", "bravo")}
	out, err = b091RunNext(t, false, forced, "E16", "--status", "delta", "--force")
	require.NoError(t, err)
	assert.Contains(t, out, "Workflow validation bypassed with --force")
	assert.Equal(t, []b091Call{{Key: "E16", Target: "delta", Opts: services.TransitionOptions{Force: true}}}, forced.calls)
}

func TestB091NextStatus_P31_AutomaticPath(t *testing.T) {
	svc := &b091Service{info: b091Info("E16", "alpha", "bravo", "charlie")}
	out, err := b091RunNext(t, true, svc, "E16")
	require.NoError(t, err)
	assert.Contains(t, out, "Use --status=\\u003cname\\u003e to specify target status for JSON output")
	assert.Empty(t, svc.calls)

	out, err = b091RunNext(t, false, svc, "E16")
	require.NoError(t, err)
	assert.Contains(t, out, "Auto-selected next status: bravo (from 2 options)")
	assert.Equal(t, []b091Call{{Key: "E16", Target: "bravo"}}, svc.calls)
}

func TestB091NextStatus_P32_ReadError(t *testing.T) {
	svc := &b091Service{infoErr: errors.New("boom")}
	_, err := b091RunNext(t, false, svc, "E16")
	require.EqualError(t, err, "failed to get epic status: boom")
	assert.Empty(t, svc.calls)
}

func TestB091NextStatus_P32_NotFoundExits1(t *testing.T) {
	svc := &b091Service{infoErr: errors.New("epic not found")}
	var err error
	stderr := captureFD(t, &os.Stderr, func() {
		_, err = b091RunNext(t, false, svc, "e16")
	})
	var exitErr *cli.ExitError
	require.ErrorAs(t, err, &exitErr)
	assert.Equal(t, 1, exitErr.Code)
	assert.True(t, exitErr.Silent)
	assert.Contains(t, stderr, "Epic E16 not found")
}
