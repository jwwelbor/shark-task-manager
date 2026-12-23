package workflow

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newCompletionTestService(t *testing.T, configJSON string) *Service {
	t.Helper()
	tmpDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(tmpDir, ".sharkconfig.json"), []byte(configJSON), 0o644))
	config.ClearWorkflowCache()
	t.Cleanup(config.ClearWorkflowCache)
	return NewService(tmpDir).ForLevel(LevelFeature)
}

func completionWorkflowCases() []struct {
	name            string
	cfg             string
	wantCanonical   string
	wantAmbiguous   bool
	wantNoCandidate bool
	checks          map[string]bool
} {
	return []struct {
		name            string
		cfg             string
		wantCanonical   string
		wantAmbiguous   bool
		wantNoCandidate bool
		checks          map[string]bool
	}{
		{
			name: "route_based_primary_archive_terminal",
			cfg: `{"feature_workflow":{"start":"draft","steps":{
				"draft":{"phase":"planning","outcomes":{"pass":"shipped"}},
				"shipped":{"phase":"done","action":"archive","primary":true,"terminal":true},
				"cancelled":{"phase":"done","terminal":true,"exclude_from_progress":true}
			}}}`,
			wantCanonical: "shipped",
			checks:        map[string]bool{"shipped": true, " SHIPPED ": true, "cancelled": false, "": false, "   ": false},
		},
		{
			name: "route_based_ambiguous_archive_terminals",
			cfg: `{"feature_workflow":{"start":"draft","steps":{
				"draft":{"phase":"planning","outcomes":{"pass":"done_a"}},
				"done_a":{"phase":"done","action":"archive","terminal":true},
				"done_b":{"phase":"done","action":"archive","terminal":true}
			}}}`,
			wantAmbiguous: true,
			checks:        map[string]bool{"done_a": false},
		},
		{
			name: "legacy_excludes_cancelled_picks_completed",
			cfg: `{"feature_workflow":{
				"status_flow_version":"1.0",
				"status_flow":{"draft":["completed","cancelled"],"completed":[],"cancelled":[]},
				"status_metadata":{
					"draft":{"phase":"planning"},
					"completed":{"phase":"done"},
					"cancelled":{"phase":"done","exclude_from_progress":true}
				},
				"special_statuses":{"_start_":["draft"],"_complete_":["cancelled","completed"]}
			}}`,
			wantCanonical: "completed",
			checks:        map[string]bool{"completed": true, "Completed": true, "cancelled": false},
		},
		{
			name: "legacy_declaration_order_when_none_excluded",
			cfg: `{"feature_workflow":{
				"status_flow_version":"1.0",
				"status_flow":{"draft":["completed","archived"],"completed":[],"archived":[]},
				"status_metadata":{
					"draft":{"phase":"planning"},
					"completed":{"phase":"done"},
					"archived":{"phase":"done"}
				},
				"special_statuses":{"_start_":["draft"],"_complete_":["completed","archived"]}
			}}`,
			wantCanonical: "completed",
			checks:        map[string]bool{"completed": true, "archived": false},
		},
		{
			name: "legacy_no_complete_returns_no_candidate",
			cfg: `{"feature_workflow":{
				"status_flow_version":"1.0",
				"status_flow":{"draft":["active"],"active":[]},
				"special_statuses":{"_start_":["draft"],"_complete_":[]}
			}}`,
			wantNoCandidate: true,
			checks:          map[string]bool{"completed": false},
		},
	}
}

func TestCompletionTerminalStatus_DecisionTable(t *testing.T) {
	for _, tc := range completionWorkflowCases() {
		t.Run(tc.name, func(t *testing.T) {
			svc := newCompletionTestService(t, tc.cfg)
			assertCompletionCase(t, svc, tc.wantCanonical, tc.wantAmbiguous, tc.wantNoCandidate, tc.checks)
		})
	}

	t.Run("nil_service", func(t *testing.T) {
		var svc *Service
		_, err := svc.CompletionTerminalStatus()
		var noCandidate *config.NoCandidateError
		require.ErrorAs(t, err, &noCandidate)
		ok, err := svc.IsCompletionTerminalStatus("completed")
		require.NoError(t, err)
		assert.False(t, ok)
	})
}

func assertCompletionCase(t *testing.T, svc *Service, wantCanonical string, wantAmbiguous, wantNoCandidate bool, checks map[string]bool) {
	t.Helper()
	got, err := svc.CompletionTerminalStatus()
	switch {
	case wantAmbiguous:
		var amb *config.AmbiguousSelectionError
		require.ErrorAs(t, err, &amb)
		for input := range checks {
			_, checkErr := svc.IsCompletionTerminalStatus(input)
			require.ErrorAs(t, checkErr, &amb)
		}
	case wantNoCandidate:
		var noCandidate *config.NoCandidateError
		require.ErrorAs(t, err, &noCandidate)
		for input := range checks {
			ok, checkErr := svc.IsCompletionTerminalStatus(input)
			require.NoError(t, checkErr)
			assert.False(t, ok)
		}
	default:
		require.NoError(t, err)
		assert.Equal(t, wantCanonical, got)
		for input, want := range checks {
			ok, checkErr := svc.IsCompletionTerminalStatus(input)
			require.NoError(t, checkErr)
			assert.Equal(t, want, ok, "input=%q", input)
		}
	}
}

func TestCompletionTerminalStatus_LegacyAllExcludedFallsBack(t *testing.T) {
	cfg := `{"feature_workflow":{
		"status_flow_version":"1.0",
		"status_flow":{"draft":["archived"],"archived":[]},
		"status_metadata":{"draft":{"phase":"planning"},"archived":{"phase":"done","exclude_from_progress":true}},
		"special_statuses":{"_start_":["draft"],"_complete_":["archived"]}
	}}`
	svc := newCompletionTestService(t, cfg)
	got, err := svc.CompletionTerminalStatus()
	require.NoError(t, err)
	assert.Equal(t, "archived", got)
	ok, err := svc.IsCompletionTerminalStatus("archived")
	require.NoError(t, err)
	assert.True(t, ok)
	assert.False(t, errors.Is(err, &config.NoCandidateError{}))
}
