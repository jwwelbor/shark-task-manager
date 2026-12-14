package contracts

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestTC007ProductionComparisonWork observes real dispatch, preview and QA.
func TestTC007ProductionComparisonWork(t *testing.T) {
	x := tc004NewLifecycle(t)
	seed, coverage := x.run(t, "seed", "fail", nil)
	x.develop(t, "bounded-dev")
	require.NoError(t, os.WriteFile(filepath.Join(x.f.project, "candidate.go"), []byte("package p\n// successor\n"), 0600))
	units := tc007TwoUnits(t, x.unitManifest(t, seed, coverage, "other.go"))
	log := filepath.Join(t.TempDir(), "review-work.jsonl")
	t.Setenv("SHARK_OTEL_ENABLED", "true")
	t.Setenv("SHARK_LOG_LEVEL", "debug")
	t.Setenv("SHARK_LOG_FORMAT", "json")
	t.Setenv("SHARK_LOG_FILE", log)
	successor, _ := x.run(t, "bounded", "pass", units)
	preview := x.preview(t, "bounded")
	require.Equal(t, 2, preview.CarriedCount)
	tc007AssertAllAngleCarry(t, x.rounds["bounded"].preview)
	tc007AssertWork(t, log, "preview", successor.RunID, coverage.OperationDigest, []string{seed.CandidateTree, successor.CandidateTree}, 1)
	standalone := filepath.Join(t.TempDir(), "standalone.jsonl")
	t.Setenv("SHARK_LOG_FILE", standalone)
	marker := filepath.Join(t.TempDir(), "provider-called")
	require.NoError(t, os.WriteFile(filepath.Join(x.tools, "codex"), []byte("#!/bin/sh\ntouch \""+marker+"\"\nexit 99\n"), 0700))
	t.Setenv("PATH", x.tools+string(os.PathListSeparator)+os.Getenv("PATH"))
	x.f.shark("run", "B001", "--review-preview", successor.RunID)
	_, err := os.Stat(marker)
	require.True(t, os.IsNotExist(err), "standalone preview must not launch a provider")
	qaLog := filepath.Join(t.TempDir(), "qa.jsonl")
	t.Setenv("SHARK_LOG_FILE", qaLog)
	tc002ApplyQA(t, x, "bounded", "pass", "bounded-qa")
	// The coordinator deliberately revalidates immediately before transition.
	tc007AssertWork(t, qaLog, "qa", successor.RunID, coverage.OperationDigest, []string{seed.CandidateTree, successor.CandidateTree}, 2)
}

func tc007AssertAllAngleCarry(t *testing.T, path string) {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	var preview struct {
		CarryUnits map[string][]struct {
			Path string `json:"path"`
		} `json:"carry_units"`
	}
	require.NoError(t, json.Unmarshal(data, &preview))
	for _, angle := range []string{"a", "b", "c", "d", "e", "f"} {
		var paths []string
		for _, unit := range preview.CarryUnits[angle] {
			paths = append(paths, unit.Path)
		}
		require.ElementsMatch(t, []string{"other.go", "impact.go"}, paths, angle)
	}
}

func tc007TwoUnits(t *testing.T, data []byte) []byte {
	t.Helper()
	var units map[string][]map[string]any
	require.NoError(t, json.Unmarshal(data, &units))
	for angle, values := range units {
		other := map[string]any{}
		for key, value := range values[0] {
			other[key] = value
		}
		other["path"] = "impact.go"
		units[angle] = append(values, other)
	}
	result, err := json.Marshal(units)
	require.NoError(t, err)
	return result
}

type tc007WorkCounts struct {
	counts map[string]int
	trees  map[string]int
}

func tc007AssertWork(t *testing.T, path, phase, run, operation string, expectedTrees []string, evaluations int) {
	t.Helper()
	groups := tc007ReadWork(t, path, phase, run, operation)
	require.Len(t, groups, evaluations)
	for _, group := range groups {
		require.Equal(t, 1, group.counts["history-index"])
		require.Equal(t, 1, group.counts["history-fold"])
		require.Equal(t, 1, group.counts["predecessor-load"])
		require.Len(t, group.trees, len(expectedTrees))
		for _, tree := range expectedTrees {
			require.NotEmpty(t, tree)
			require.Equal(t, 1, group.trees[tree])
		}
	}
}

func tc007ReadWork(t *testing.T, path, phase, run, operation string) map[string]*tc007WorkCounts {
	t.Helper()
	file, err := os.Open(path)
	require.NoError(t, err)
	defer file.Close()
	groups := map[string]*tc007WorkCounts{}
	matched := map[string]bool{}
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		var event tc007WorkEvent
		require.NoError(t, json.Unmarshal(scanner.Bytes(), &event))
		if event.Message != "review.comparison.work" || event.Phase != phase {
			continue
		}
		recordWorkEvent(t, groups, matched, event, run, phase, operation)
	}
	require.NoError(t, scanner.Err())
	for id := range groups {
		if !matched[id] {
			delete(groups, id)
		}
	}
	return groups
}

type tc007WorkEvent struct {
	Message                      string `json:"msg"`
	Kind, Phase, Operation, Tree string
	Run                          string `json:"run_id"`
	Evaluation                   string `json:"evaluation_id"`
	Cutoff                       int64
}

func recordWorkEvent(t *testing.T, groups map[string]*tc007WorkCounts, matched map[string]bool, event tc007WorkEvent, run, phase, operation string) {
	t.Helper()
	require.NotEmpty(t, event.Evaluation)
	group := groups[event.Evaluation]
	if group == nil {
		group = &tc007WorkCounts{counts: map[string]int{}, trees: map[string]int{}}
		groups[event.Evaluation] = group
	}
	if event.Run == run {
		matched[event.Evaluation] = true
	}
	group.counts[event.Kind]++
	if event.Kind == "history-index" && phase == "qa" {
		require.Positive(t, event.Cutoff)
	}
	if event.Kind == "tree-read" {
		group.trees[event.Tree]++
	}
	if event.Kind == "predecessor-load" {
		require.Equal(t, operation, event.Operation)
	}
}
