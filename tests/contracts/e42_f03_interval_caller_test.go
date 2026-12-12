package contracts

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/stretchr/testify/require"
)

func TestTC002ScopedFindingImpactAtDispatchAdmissionAndQA(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, path              string
		inputs                  []string
		wantDisposition, reason string
		primary                 bool
	}{
		{"unaffected", "other.go", []string{}, "carried", "", false},
		{"related path", "impact.go", []string{}, "fresh", "finding", false},
		{"primary path", "impact.go", []string{}, "fresh", "finding", true},
		{"related input", "other.go", []string{"impact.go"}, "fresh", "finding", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			x := tc004NewLifecycle(t)
			if c.primary {
				tc002UsePrimaryImpactFinding(t, x)
			}
			first, coverage := x.run(t, "first", "fail", nil)
			x.develop(t, "finding-dev")
			require.NoError(t, os.WriteFile(filepath.Join(x.f.project, "candidate.go"), []byte("package p\n// successor\n"), 0600))
			units := tc002UnitsWithInputs(t, x.unitManifest(t, first, coverage, c.path), c.inputs)
			_, _ = x.run(t, "successor", "pass", units)
			tc002AssertPreviewUnit(t, x.rounds["successor"].preview, c.path, c.wantDisposition, c.reason)
			tc002ApplyQA(t, x, "successor", "pass", "finding-qa")
		})
	}
}

func tc002UnitsWithInputs(t *testing.T, data []byte, inputs []string) []byte {
	t.Helper()
	var units map[string][]map[string]any
	require.NoError(t, json.Unmarshal(data, &units))
	for _, angle := range []string{"a", "b", "c", "d", "e", "f"} {
		units[angle][0]["inputs"] = inputs
	}
	data, err := json.Marshal(units)
	require.NoError(t, err)
	return data
}

func tc002AssertPreviewUnit(t *testing.T, path, target, disposition, reason string) {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	var preview struct {
		Units []struct {
			Path        string `json:"path"`
			Disposition string `json:"disposition"`
			Reason      string `json:"reason"`
		} `json:"units"`
	}
	require.NoError(t, json.Unmarshal(data, &preview))
	count := 0
	for _, item := range preview.Units {
		if item.Path != target {
			continue
		}
		require.Equal(t, disposition, item.Disposition)
		if reason == "" {
			require.Empty(t, item.Reason)
		} else {
			require.True(t, strings.Contains(strings.ToLower(item.Reason), reason), item.Reason)
		}
		count++
	}
	require.Equal(t, 6, count)
}

func TestTC002ForcedAndInvalidPredecessorReopenAtDispatch(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"forced", "invalid predecessor"} {
		t.Run(mode, func(t *testing.T) {
			x := tc004NewLifecycle(t)
			first, coverage := x.run(t, "seed", "fail", nil)
			x.develop(t, "reopen-dev")
			if mode == "forced" {
				x.f.shark("status", "set", "B001", "development", "--force", "--reason", "exercise forced review interval")
				x.develop(t, "forced-dev")
			} else {
				dir := filepath.Join(x.f.project, ".shark", "runs", first.RunID)
				require.NoError(t, os.WriteFile(filepath.Join(dir, "review-coverage.json"), []byte("{"), 0600))
			}
			require.NoError(t, os.WriteFile(filepath.Join(x.f.project, "candidate.go"), []byte("package p\n// successor\n"), 0600))
			_, _ = x.run(t, "successor", "pass", x.unitManifest(t, first, coverage, "other.go"))
			reason := "invalid predecessor"
			if mode == "forced" {
				reason = "forced"
			}
			tc002AssertPreviewUnit(t, x.rounds["successor"].preview, "other.go", "fresh", reason)
			tc002ApplyQA(t, x, "successor", "pass", "reopen-qa")
		})
	}
}

// A force voids the predecessors it postdates. A complete review made after it
// is a new predecessor and must carry again.
func TestTC002ForceVoidsOnlyEarlierPredecessors(t *testing.T) {
	t.Parallel()
	cases := []struct{ name, predecessor, disposition, reason string }{
		{"post-force receipt", "successor", "carried", ""},
		{"pre-force receipt", "first", "fresh", "predecessor"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			x := tc004NewLifecycle(t)
			receipts := map[string]*gaterun.CaptureReceipt{}
			coverages := map[string]*gaterun.ReviewCoverage{}
			receipts["first"], coverages["first"] = x.run(t, "first", "fail", nil)
			x.develop(t, "window-dev")
			x.f.shark("status", "set", "B001", "development", "--force", "--reason", "exercise forced review interval")
			x.develop(t, "forced-dev")
			tc002ChangeCandidate(t, x, "successor")
			receipts["successor"], coverages["successor"] = x.run(t, "successor", "fail", x.unitManifest(t, receipts["first"], coverages["first"], "other.go"))
			tc002AssertPreviewUnit(t, x.rounds["successor"].preview, "other.go", "fresh", "forced")
			// Dispatch must not even select the receipt that predates the force.
			require.Empty(t, receipts["successor"].PredecessorRun)
			x.develop(t, "post-force-dev")
			tc002ChangeCandidate(t, x, "third")
			third, _ := x.run(t, "third", "pass", x.unitManifest(t, receipts[c.predecessor], coverages[c.predecessor], "other.go"))
			require.Equal(t, receipts["successor"].RunID, third.PredecessorRun)
			tc002AssertPreviewUnit(t, x.rounds["third"].preview, "other.go", c.disposition, c.reason)
			tc002ApplyQA(t, x, "third", "pass", "force-window-qa")
		})
	}
}

func tc002ChangeCandidate(t *testing.T, x *tc004Lifecycle, label string) {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(x.f.project, "candidate.go"), []byte("package p\n// "+label+"\n"), 0600))
}

func tc002UsePrimaryImpactFinding(t *testing.T, x *tc004Lifecycle) {
	t.Helper()
	provider := strings.Replace(tc004Provider, "finding={'file':'candidate.go'", "finding={'file':'impact.go'", 1)
	provider = strings.Replace(provider, "'related_files':['impact.go']", "'related_files':[]", 1)
	require.NotEqual(t, tc004Provider, provider)
	require.NoError(t, os.WriteFile(filepath.Join(x.tools, "codex"), []byte(provider), 0700))
}
