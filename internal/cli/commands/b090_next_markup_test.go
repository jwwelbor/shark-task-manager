package commands

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	b090PlainPlan  = "Coverage index: happy-path regression only.\n"
	b090MarkupPlan = "| Obligation | a<br>b |\n\n<p>Paragraph</p>\n\n" +
		"<details><summary>More</summary>\nHidden\n</details>\n"
)

type b090DispatchCase struct {
	name  string
	title string
	plan  string
}

// B090 A5: the same development dispatch, without and then with markup in the
// approved plan and the title.
var b090DispatchCases = []b090DispatchCase{
	{name: "without markup", title: "Fixture bug", plan: b090PlainPlan},
	{name: "with markup in plan and title", title: "Fixture<br>bug", plan: b090MarkupPlan},
}

func TestB090NextIgnoresOrdinaryMarkup(t *testing.T) {
	resetB036TemplateState()
	t.Cleanup(resetB036TemplateState)
	t.Cleanup(config.ClearWorkflowCache)

	fixture := newBugDecisionDispatchFixture(t)
	stage := bugDecisionDispatchStages[2]
	require.Equal(t, "development", stage.status)

	for _, tc := range b090DispatchCases {
		t.Run(tc.name, func(t *testing.T) {
			fixture.plan.Bytes = []byte(tc.plan)
			response, stderr := fixture.dispatchWithTitle(t, stage, tc.title)

			assert.Empty(t, response.UnresolvedPlaceholders)
			assert.NotContains(t, stderr, "[shark-stats] WARN")
			assert.Contains(t, response.Prompt, tc.title)
			assert.True(t, strings.HasSuffix(response.Prompt, "\n\n"+tc.plan+"\n"),
				"dispatch changed the approved plan bytes")
			assert.Equal(t, promptSHA256(response.Prompt), response.PromptSHA256)
			assert.Equal(t, len(response.Prompt), response.PromptBytes)
		})
	}
}

func (f *bugDecisionDispatchFixture) dispatchWithTitle(
	t *testing.T,
	stage bugDecisionDispatchStage,
	title string,
) (response NextResponse, stderr string) {
	t.Helper()
	transitioner, generator, _ := f.stageHarness(t, stage)
	generator.vars["title"] = title
	cache := &nextAdapterCache{
		entries: map[string]*nextAdapters{
			"bug": {transitioner: transitioner, generator: generator, actionSvc: f.actionSvc},
		},
		bugWorkflow:     f.workflowSvc.ForLevel("bug").GetWorkflow(),
		approvedBugPlan: f.loadPlan,
	}
	var out string
	var err error
	stderr = captureStderrOutput(func() {
		out, err = runHarnessNextCommand(t, cache, []string{f.key, "--workdir", f.workerDir})
	})
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal([]byte(out), &response))
	return response, stderr
}

// B090 A6: a genuine token still reaches the field and the warning at both
// production annotation callers.
func TestB090GenuineTokenStillWarnsBesideMarkup(t *testing.T) {
	resp := NextResponse{EntityKey: "B090", Prompt: "a<br>b then <task_id>"}
	callers := map[string]func(NextResponse) (NextResponse, string){
		"next": func(in NextResponse) (out NextResponse, stderr string) {
			stderr = captureStderrOutput(func() {
				out = annotateUnresolvedPlaceholders(in)
				warnUnresolvedPlaceholdersToStderr(out)
			})
			return out, stderr
		},
		"plan": func(in NextResponse) (out NextResponse, stderr string) {
			stderr = captureStderrOutput(func() { out = preparePlanNextResponseForOutput(in) })
			return out, stderr
		},
	}
	for name, annotate := range callers {
		t.Run(name, func(t *testing.T) {
			got, stderr := annotate(resp)
			assert.Equal(t, []string{"<task_id>"}, got.UnresolvedPlaceholders)
			assert.Contains(t, stderr, "[shark-stats] WARN: B090 has 1 unresolved placeholders")
			assert.Equal(t, resp.Prompt, got.Prompt)
		})
	}
}
