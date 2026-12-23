package commands

import (
	"errors"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A17: makeRunSetStatus (inventory rows P34 to P36).

func b091RunSet(t *testing.T, jsonMode bool, svc *b091Service, args ...string) (string, error) {
	t.Helper()
	cmd := makeSetStatusCmd("epic", func() entityTransitioner { return svc })
	return b091Execute(t, jsonMode, cmd, args...)
}

func TestB091SetStatus_P34_Inputs(t *testing.T) {
	svc := &b091Service{}
	_, err := b091RunSet(t, false, svc, " e16 ", " ACTIVE ", "--force", "--reason", "why", "--agent", "dev")
	require.NoError(t, err)
	assert.Equal(t, []b091Call{{Key: "E16", Target: "active", Opts: services.TransitionOptions{
		Force: true, Reason: "why", Agent: "dev",
	}}}, svc.calls)

	t.Setenv("SHARK_ACTOR", "env-actor")
	plain := &b091Service{}
	_, err = b091RunSet(t, false, plain, "E16", "active")
	require.NoError(t, err)
	assert.Equal(t, []b091Call{{Key: "E16", Target: "active"}}, plain.calls, "no actor default")
}

func TestB091SetStatus_P35_OtherError(t *testing.T) {
	svc := &b091Service{transErr: errors.New("boom")}
	_, err := b091RunSet(t, false, svc, "E16", "active")
	require.EqualError(t, err, "failed to set epic status: boom")
}

func TestB091SetStatus_P35_ReasonRequiredExits3(t *testing.T) {
	_, err := b091RunSet(t, false, &b091Service{transErr: errors.New("a reason required here")}, "E16", "active")
	var exitErr *cli.ExitError
	require.ErrorAs(t, err, &exitErr)
	assert.Equal(t, 3, exitErr.Code)
}

func TestB091SetStatus_P35_ReasonIsRequiredExits3(t *testing.T) {
	_, err := b091RunSet(t, false, &b091Service{transErr: errors.New("reason is required")}, "E16", "active")
	var exitErr *cli.ExitError
	require.ErrorAs(t, err, &exitErr)
	assert.Equal(t, 3, exitErr.Code)
}

func TestB091SetStatus_P35_NotFoundExits1(t *testing.T) {
	_, err := b091RunSet(t, false, &b091Service{transErr: errors.New("epic not found")}, "E16", "active")
	var exitErr *cli.ExitError
	require.ErrorAs(t, err, &exitErr)
	assert.Equal(t, 1, exitErr.Code)
}

func TestB091SetStatus_P36_Output(t *testing.T) {
	full := &services.TransitionResult{
		EntityKey: "E16", FromStatus: "bravo", ToStatus: "alpha", Transitioned: true,
		IsBackward: true, IsForced: true, Reason: "rework", ChildCount: 2,
	}
	out, err := b091RunSet(t, false, &b091Service{result: full}, "E16", "alpha")
	require.NoError(t, err)
	for _, fragment := range []string{
		"Epic E16: bravo -> alpha", "Reason: rework", "Workflow validation was bypassed with --force",
		"2 child entities remain in current states.",
	} {
		assert.Contains(t, out, fragment)
	}

	forward := &services.TransitionResult{EntityKey: "E16", FromStatus: "alpha", ToStatus: "bravo", Reason: "go"}
	out, err = b091RunSet(t, false, &b091Service{result: forward}, "E16", "bravo")
	require.NoError(t, err)
	for _, absent := range []string{"Reason:", "bypassed", "child entities"} {
		assert.NotContains(t, out, absent)
	}

	out, err = b091RunSet(t, true, &b091Service{result: full}, "E16", "alpha")
	require.NoError(t, err)
	want, err := b091Output(t, true, func() error { return cli.OutputJSON(full) })
	require.NoError(t, err)
	assert.JSONEq(t, want, out)
}
