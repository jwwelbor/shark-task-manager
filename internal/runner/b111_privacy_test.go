package runner

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestB111_O4_QuestionHandoffsDoNotCapture(t *testing.T) {
	for _, tc := range []struct{ name, stdout, outcome string }{
		{"admitted", `QUESTION_RESPONSE_JSON: {"summary":"answer","evidence_pointer":"docs/a.md"}`, "completed"},
		{"failed", "private invalid reply", "failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			buf := captureSlog(t)
			root := t.TempDir()
			trans := &b099Transitioner{reads: []b099Read{b099Status("open", "answered")}}
			deps := b099Deps(trans, b099Actions(map[string]string{"open": config.ActionSpawnAgent}))
			deps.Dispatchers = b099Dispatch(&DispatchResult{Stdout: tc.stdout, Command: "private", Stderr: "private"}, nil)
			deps.Placeholders = &MockPlaceholderGen{GenerateFunc: func(context.Context, string) (map[string]string, error) {
				return map[string]string{"current_responder": "alice"}, nil
			}}
			deps.QuestionResponses = QuestionResponsePersisterFunc(func(context.Context, QuestionResponseHandoff) error { return nil })
			ctrl, err := NewRunController(deps)
			require.NoError(t, err)
			result, err := ctrl.Run(context.Background(), "Q001", RunOptions{EntityType: "question", SessionID: "sess", RunID: "question", ProjectRoot: root, Observability: obsWithTranscripts(0, true)})
			require.NoError(t, err)
			assert.Equal(t, tc.outcome, result.Outcome)
			require.Len(t, result.Stages, 1)
			assert.Empty(t, result.Stages[0].OutputSummary)
			_, err = os.Stat(filepath.Join(root, ".shark"))
			assert.True(t, os.IsNotExist(err))
			for _, event := range parseEvents(t, buf) {
				assert.NotContains(t, event, "transcript_path")
			}
			assert.Empty(t, trans.targets)
		})
	}
}
