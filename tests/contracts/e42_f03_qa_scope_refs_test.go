package contracts

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// QA identifies one reviewed candidate. A second scope or material reference
// beside the approved one must refuse the result, in either order.
func TestTC005QARefusesContradictoryEvidenceReferences(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, kind string
		first      bool
		want       string
	}{
		{"scope-after", "bug_review_scope", false, "exactly one bug_review_scope"},
		{"scope-before", "bug_review_scope", true, "exactly one bug_review_scope"},
		{"unapproved-material", "bug_review_material_impacts", false, "bug_review_material_impacts"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			x := tc004NewLifecycle(t)
			x.run(t, "first", "pass", nil)
			round := x.rounds["first"]
			data, err := os.ReadFile(round.result)
			require.NoError(t, err)
			extra := tc005OtherScopeRef(t, x, round.receipt.CandidateRoot)
			extra["kind"] = c.kind
			x.f.shark("claim", "B001", "--session", "qa-refs", "--by", "qa")
			output, err := tc005ApplyQAWithRef(t, x, data, extra, c.first, "qa-"+c.name, round.receipt.CandidateRoot)
			require.Error(t, err, string(output))
			require.Contains(t, string(output), c.want)
		})
	}
}

func tc005OtherScopeRef(t *testing.T, x *tc004Lifecycle, candidateRoot string) map[string]any {
	t.Helper()
	other := []byte(`{"candidate_commit":"` + strings.Repeat("a", 40) + `"}`)
	for _, root := range []string{x.f.project, candidateRoot} {
		require.NoError(t, os.MkdirAll(filepath.Join(root, ".shark"), 0700))
		require.NoError(t, os.WriteFile(filepath.Join(root, ".shark", "other-scope.json"), other, 0600))
	}
	return map[string]any{"kind": "bug_review_scope", "pointer": ".shark/other-scope.json", "summary": fmt.Sprintf("sha256:%x", sha256.Sum256(other))}
}

func tc005ApplyQAWithRef(t *testing.T, x *tc004Lifecycle, accepted []byte, extra map[string]any, first bool, run, workdir string) ([]byte, error) {
	t.Helper()
	var envelope map[string]any
	require.NoError(t, json.Unmarshal(accepted, &envelope))
	refs, ok := envelope["evidence"].([]any)
	require.True(t, ok)
	at := len(refs)
	if first {
		at = 0
	}
	envelope["evidence"] = slices.Insert(refs, at, any(extra))
	data, err := json.Marshal(envelope)
	require.NoError(t, err)
	result := filepath.Join(t.TempDir(), "qa.json")
	require.NoError(t, os.WriteFile(result, data, 0600))
	cmd := exec.Command(x.f.binary, "run", "B001", "--apply-result", result, "--run-id", run, "--session", "qa-refs", "--workdir", workdir, "--db", x.f.dbPath, "--json")
	cmd.Dir = x.f.project
	return cmd.CombinedOutput()
}
