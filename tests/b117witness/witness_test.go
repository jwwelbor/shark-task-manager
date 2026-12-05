package b117witness

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

var sample = []Entry{
	{ID: "A", Kind: "behavioral", Test: "TestB117A"},
	{ID: "B", Kind: "behavioral", Test: "TestB117B"},
	{ID: "E", Kind: "evidence"},
}

func TestB117WitnessCheckAcceptsCompleteSet(t *testing.T) {
	lines := []Line{{"A", "TestB117A/sub"}, {"B", "TestB117B"}}
	require.NoError(t, Check(sample, "id1", "id1", lines))
}

func TestB117WitnessCheckAllowsRepeatedIDFromSubtests(t *testing.T) {
	lines := []Line{{"A", "TestB117A/first"}, {"A", "TestB117A/second"}, {"B", "TestB117B"}}
	require.NoError(t, Check(sample, "id1", "id1", lines))
}

// The checker must name exactly the omitted witness while the other
// assertion and both tests still ran.
func TestB117WitnessCheckRejectsOmittedWitness(t *testing.T) {
	err := Check(sample, "id1", "id1", []Line{{"A", "TestB117A"}})
	require.ErrorContains(t, err, "missing witness B")
	require.NotContains(t, err.Error(), "missing witness A")
}

func TestB117WitnessCheckRejectsUnknownMisattributedStaleAndDuplicate(t *testing.T) {
	ok := []Line{{"A", "TestB117A"}, {"B", "TestB117B"}}
	require.ErrorContains(t, Check(sample, "id1", "id1", append(ok, Line{"Z", "TestB117A"})), "unknown witness ID Z")
	require.ErrorContains(t, Check(sample, "id1", "id1", append(ok, Line{"E", "TestB117A"})), "non-behavioral ID E")
	require.ErrorContains(t, Check(sample, "id1", "id1", []Line{{"A", "TestB117B"}, {"B", "TestB117B"}}), "inventory maps it to TestB117A")
	require.ErrorContains(t, Check(sample, "old", "new", ok), "stale witnesses")
	require.ErrorContains(t, Check(append(sample, Entry{ID: "A", Kind: "evidence"}), "i", "i", ok), "duplicate inventory ID A")
}

func TestB117WitnessRecordSkipsFailedAndUnsetRecording(t *testing.T) {
	path := filepath.Join(t.TempDir(), "w")
	require.NoError(t, os.WriteFile(path, nil, 0o600))
	t.Setenv(EnvFile, path)
	Record(t, "X")
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Contains(t, string(data), `"id":"X","test":"TestB117WitnessRecordSkipsFailedAndUnsetRecording"`)
	t.Setenv(EnvFile, "")
	Record(t, "Y")
	data, _ = os.ReadFile(path)
	require.NotContains(t, string(data), `"Y"`)
}
