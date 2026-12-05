package runner

import (
	"context"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/stretchr/testify/require"
)

func b110Witness(t *testing.T, clause string, want, got any) {
	t.Helper()
	require.Equal(t, want, got, clause)
	t.Logf("B110_WITNESS %s", clause)
}

func TestB110_HoldUsesPinnedRouteAndWarning(t *testing.T) {
	step := b099Step("development", map[string]string{"pass": "completed", "blocked": "blocked"}, "completed", "blocked")
	post := b099Step("qa", map[string]string{"pass": "completed", "blocked": "on_hold"}, "completed", "on_hold")
	for name, stdout := range map[string]string{"missing": "No verdict.", "decorated": "**RECOMMENDED OUTCOME: fail**"} {
		t.Run(name, func(t *testing.T) {
			held := b099Reply(t, stdout, step, post, b099Status("blocked"))
			held.moved(t, "blocked", "blocked")
			warnings := eventsByMsg(held.events, b099HoldMessage)
			require.Len(t, warnings, 1)
			b110Witness(t, "hold.warning", [4]any{"WARN", b099Key, "development", "blocked"},
				[4]any{warnings[0]["level"], warnings[0]["entity_key"], warnings[0]["status"], warnings[0]["target_status"]})
		})
	}
	t.Run("explicit_blocked", func(t *testing.T) {
		explicit := b099Reply(t, "RECOMMENDED OUTCOME: blocked", step, post, b099Status("on_hold"))
		explicit.movedExplicit(t, "on_hold", "blocked")
		b110Witness(t, "hold.explicit-no-warning", 0, len(eventsByMsg(explicit.events, b099HoldMessage)))
	})
}

func TestB110_LegacyParserPreservation(t *testing.T) {
	for _, tc := range []struct{ name, reply, diagnostic string }{
		{"malformed", `{"outcome":`, "invalid JSON outcome in worker stdout"},
		{"wrong_type", `{"outcome":true}`, "into Go struct field .outcome of type string"},
		{"blank_json", `{"outcome":" "}`, `unknown outcome ""`},
		{"blank_line", "RECOMMENDED OUTCOME:", `unknown outcome ""`},
		{"unknown_json", `{"outcome":"bogus"}`, `unknown outcome "bogus"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := b099Reply(t, tc.reply, b099Dev())
			r.rejected(t, tc.diagnostic)
			b110Witness(t, "parser.no-transition", 0, len(r.transitioner.options))
		})
	}
	for name, stdout := range map[string]string{
		"prose_example":  "The example object was {\"outcome\":\"fail\"}.",
		"fenced_example": "```json\n{\"outcome\":\"fail\"}\n```",
	} {
		t.Run(name, func(t *testing.T) {
			r := b099Reply(t, stdout, b099Dev(), b099Dev(), b099Status("blocked"))
			r.moved(t, "blocked", "blocked")
			b110Witness(t, "parser.example-holds", "blocked", r.result.FinalStatus)
		})
	}
}

func TestB110_AutomaticAndCascadeKeepTransitionMetadata(t *testing.T) {
	for name, entity := range map[string]string{config.ActionAdvanceStatus: "task", config.ActionCascade: "feature"} {
		t.Run(name, func(t *testing.T) {
			initial := b099Step("active", map[string]string{"finished": "completed"}, "completed", "blocked")
			post := b099Step("active", map[string]string{"pass": "blocked", "published": "completed"}, "completed", "blocked")
			tr := &b099Transitioner{reads: []b099Read{initial, post}}
			deps := b099Deps(tr, b099Actions(map[string]string{"active": name}))
			deps.ChildrenSvc = b099Children(b099AllTerminal)
			deps.RunChild = b099ChildRunner(nil, nil)
			ctrl, err := NewRunController(deps)
			require.NoError(t, err)
			result, err := ctrl.Run(context.Background(), b099Key, RunOptions{EntityType: entity, SessionID: "auto-session"})
			require.NoError(t, err)
			require.Empty(t, result.Error)
			b110Witness(t, "auto.target", []string{"completed"}, tr.targets)
			outcome := map[string]string{config.ActionAdvanceStatus: "published", config.ActionCascade: "finished"}[name]
			b110Witness(t, "auto.metadata", []services.TransitionOptions{{
				FromStatus: "active", Outcome: outcome, SessionID: "auto-session", GuardAdvance: true, ExpectedSource: "active",
			}}, tr.options)
		})
	}
}

func TestB110_ResearchCheckoutForExplicitLegacyOutcome(t *testing.T) {
	parent, worker := b099Repository(t)
	for _, tc := range []struct{ name, root string }{{"resolved", worker}, {"outside_repository", t.TempDir()}} {
		t.Run(tc.name, func(t *testing.T) {
			step := b099Step("research", map[string]string{"fail": "completed"}, "completed")
			tr := &b099Transitioner{reads: []b099Read{step}}
			deps := b099Deps(tr, b099Actions(map[string]string{"research": config.ActionSpawnAgent}))
			deps.Dispatchers = b099Dispatch(&DispatchResult{Stdout: "RECOMMENDED OUTCOME: fail"}, nil)
			opts := RunOptions{EntityType: "bug", ProjectRoot: parent, WorkingDir: tc.root, SessionID: "research-session"}
			if tc.name == "outside_repository" {
				b099Run(t, deps, opts, b099Want{outcome: "failed", final: "research", phase: "research_evidence_root",
					errText: "repository", completed: 1, stages: 1})
				b110Witness(t, "dispatch.research-root-error", 0, len(tr.options))
				return
			}
			b099Run(t, deps, opts, b099Want{outcome: "completed", final: "completed", completed: 1, stages: 1, targets: []string{"completed"}})
			b110Witness(t, "dispatch.research-options", []services.TransitionOptions{{
				SessionID: "research-session", FromStatus: "research", Outcome: "fail", GuardAdvance: true,
				SynthesizeBackwardReason: "fail", ResearchArtifactRoot: worker,
			}}, tr.options)
		})
	}
}
