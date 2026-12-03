package commands

import (
	"context"
	"errors"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A16: the target and full TransitionOptions that runStatusAdvance passes to
// the transition service.

func TestB091Advance_P1_GuardFollowsConfig(t *testing.T) {
	cases := []struct {
		name  string
		cfg   *config.Config
		err   error
		guard bool
	}{
		{"enabled", &config.Config{AdvanceGuard: &config.AdvanceGuardConfig{Enabled: true}}, nil, true},
		{"disabled", &config.Config{AdvanceGuard: &config.AdvanceGuardConfig{}}, nil, false},
		{"absent", &config.Config{}, nil, false},
		{"nil_config", nil, nil, false},
		{"config_error", &config.Config{AdvanceGuard: &config.AdvanceGuardConfig{Enabled: true}}, errors.New("boom"), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc := &b091Service{info: b091Info(b091TaskKey, "alpha", "bravo")}
			b091Advance(t, svc)
			advanceConfig = func() (*config.Config, error) { return tc.cfg, tc.err }
			_, err := b091RunAdvance(t, map[string]string{"agent": "dev"})
			require.NoError(t, err)
			assert.Equal(t, []b091Call{{Key: b091TaskKey, Target: "bravo", Opts: services.TransitionOptions{
				Agent: "dev", Outcome: "bravo", GuardAdvance: tc.guard,
			}}}, svc.calls)
		})
	}
}

func TestB091Advance_P2_P3_P4_GuardFlags(t *testing.T) {
	svc := &b091Service{info: b091Info(b091TaskKey, "alpha", "bravo")}
	b091Advance(t, svc)
	_, err := b091RunAdvance(t, map[string]string{
		"session": " s1 ", "from-status": " draft ", "force-repeat": "true", "agent": "dev",
	})
	require.NoError(t, err)
	assert.Equal(t, []b091Call{{Key: b091TaskKey, Target: "bravo", Opts: services.TransitionOptions{
		Agent: "dev", Outcome: "bravo", SessionID: "s1", FromStatus: "draft", ForceRepeat: true,
	}}}, svc.calls)
}

func TestB091Advance_P6_P7_P8_Outcome(t *testing.T) {
	cases := []struct {
		name     string
		outcomes map[string]string
		flags    map[string]string
		reason   string
	}{
		{"folded", map[string]string{"pass": "qa"}, map[string]string{"outcome": " PASS "}, "release outcome: pass"},
		{"mixed_case_key", map[string]string{"Pass": "qa"}, map[string]string{"outcome": "pass"}, "release outcome: pass"},
		{"explicit_reason", map[string]string{"pass": "qa"}, map[string]string{"outcome": "pass", "reason": "mine"}, "mine"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			info := b091Info(b091TaskKey, "alpha", "bravo", "qa")
			info.Outcomes = tc.outcomes
			svc := &b091Service{info: info}
			b091Advance(t, svc)
			tc.flags["agent"] = "dev"
			_, err := b091RunAdvance(t, tc.flags)
			require.NoError(t, err)
			require.Equal(t, []b091Call{{Key: b091TaskKey, Target: "qa", Opts: services.TransitionOptions{
				Agent: "dev", Outcome: "pass", Reason: tc.reason,
			}}}, svc.calls)
			t.Log("B110_WITNESS manual.cli-reason")
		})
	}
}

func TestB091Advance_P10_DefaultTarget(t *testing.T) {
	svc := &b091Service{info: b091Info(b091TaskKey, "alpha", "bravo", "charlie")}
	b091Advance(t, svc)
	_, err := b091RunAdvance(t, map[string]string{"reason": "why", "agent": "dev"})
	require.NoError(t, err)
	assert.Equal(t, []string{b091TaskKey}, svc.reads)
	assert.Equal(t, []b091Call{{Key: b091TaskKey, Target: "bravo", Opts: services.TransitionOptions{
		Reason: "why", Agent: "dev", Outcome: "bravo",
	}}}, svc.calls)
}

func TestB091Advance_P15_QuestionBlockStopsWrite(t *testing.T) {
	svc := &b091Service{info: b091Info(b091TaskKey, "alpha", "bravo")}
	b091Advance(t, svc)
	blocked := errors.New("question blocked")
	advanceQuestionBlocker = func() questionBlockChecker {
		return questionBlockerFunc(func(context.Context, models.EntityType, string) (*services.QuestionBlock, error) {
			return nil, blocked
		})
	}
	_, err := b091RunAdvance(t, nil)
	require.ErrorIs(t, err, blocked)
	assert.Empty(t, svc.calls)
}

func TestB091Advance_P15_TransitionErrorWrapped(t *testing.T) {
	cause := errors.New("boom")
	svc := &b091Service{info: b091Info(b091TaskKey, "alpha", "bravo"), transErr: cause}
	b091Advance(t, svc)
	_, err := b091RunAdvance(t, nil)
	require.ErrorIs(t, err, cause)
	assert.EqualError(t, err, "failed to transition status: boom")
	assert.Len(t, svc.calls, 1)
}
