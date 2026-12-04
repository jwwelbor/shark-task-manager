package runner

import (
	"context"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
)

// B110: only an explicit worker outcome asks the shared flow to synthesize a
// backward-transition reason; a defaulted hold and non-reply paths never do.
func TestB110_SynthesisRequestOnlyForExplicitOutcome(t *testing.T) {
	cases := map[string]struct {
		stdout, wantTarget, wantSynth string
	}{
		"explicit_fail":  {"RECOMMENDED OUTCOME: fail", "draft", "fail"},
		"explicit_pass":  {"RECOMMENDED OUTCOME: pass", "review", "pass"},
		"defaulted_hold": {"no outcome here", "blocked", ""},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			calls := 0
			var got services.TransitionOptions
			var target string
			transitioner := &MockTransitioner{
				GetNextStatusFunc: func(context.Context, string) (*services.NextStatusInfo, error) {
					calls++
					if calls > 2 {
						return &services.NextStatusInfo{CurrentStatus: "completed", IsTerminal: true}, nil
					}
					return &services.NextStatusInfo{
						CurrentStatus: "development",
						Outcomes:      map[string]string{"pass": "review", "fail": "draft", "blocked": "blocked"},
						AvailableTransitions: []services.TransitionInfoWithAction{
							{TransitionInfo: workflow.TransitionInfo{TargetStatus: "review"}},
						},
					}, nil
				},
				TransitionStatusFunc: func(_ context.Context, _ string, to string, o services.TransitionOptions) (*services.TransitionResult, error) {
					got, target = o, to
					return &services.TransitionResult{ToStatus: to}, nil
				},
			}
			actionSvc := &MockActionService{
				GetStatusActionPopulatedFunc: func(context.Context, string, map[string]string) (*config.PopulatedAction, error) {
					return &config.PopulatedAction{Action: config.ActionSpawnAgent, Provider: "anthropic", Instruction: "x"}, nil
				},
			}
			dispatchers := map[string]AgentDispatcher{
				"anthropic": &MockDispatcher{DispatchFunc: func(context.Context, DispatchInput) (*DispatchResult, error) {
					return &DispatchResult{Stdout: tc.stdout}, nil
				}},
			}
			if _, err := makeController(t, transitioner, actionSvc, dispatchers).Run(context.Background(), "E07-F01-001", RunOptions{}); err != nil {
				t.Fatalf("Run() error = %v", err)
			}
			if target != tc.wantTarget || got.SynthesizeBackwardReason != tc.wantSynth || got.Reason != "" {
				t.Fatalf("target=%q synth=%q reason=%q, want %q/%q/empty", target, got.SynthesizeBackwardReason, got.Reason, tc.wantTarget, tc.wantSynth)
			}
		})
	}
}
