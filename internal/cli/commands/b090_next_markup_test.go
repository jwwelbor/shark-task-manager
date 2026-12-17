package commands

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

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
