package contracts

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestTC005AdmissionReportsAllAngleCoverageGaps(t *testing.T) {
	t.Parallel()
	f := prepareTC001CompleteReview(t)
	writeTC001ReviewResult(t, f, "pass")
	data, err := os.ReadFile(f.resultPath)
	require.NoError(t, err)
	var envelope map[string]any
	require.NoError(t, json.Unmarshal(data, &envelope))
	refs := envelope["evidence"].([]any)
	angleRef, reportRef := tc003Ref(t, refs, "bug_review_angles"), tc003Ref(t, refs, "bug_review_report")
	anglePath := filepath.Join(f.project, angleRef["pointer"].(string))
	reportPath := filepath.Join(f.project, reportRef["pointer"].(string))
	angles := tc003ReadJSON(t, anglePath)
	for _, name := range []string{"a", "b"} {
		angle := angles[name].(map[string]any)
		files := []any{}
		for _, file := range angle["reviewed_files"].([]any) {
			if file != "candidate.go" {
				files = append(files, file)
			}
		}
		angle["reviewed_files"] = files
	}
	data, err = json.Marshal(angles)
	require.NoError(t, err)
	hash := tc003WriteArtifact(t, anglePath, data, angleRef)
	report, err := os.ReadFile(reportPath)
	require.NoError(t, err)
	reportText := regexp.MustCompile("(\\*\\*Angle results SHA-256:\\*\\* `)[0-9a-f]{64}").ReplaceAllString(string(report), "${1}"+hash)
	tc003WriteArtifact(t, reportPath, []byte(reportText), reportRef)
	data, err = json.Marshal(envelope)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(f.resultPath, data, 0600))
	cmd := exec.Command(f.binary, "run", "B001", "--apply-result", f.resultPath, "--run-id", "tc005-gaps", "--session", "fixture-session", "--db", f.dbPath, "--json")
	cmd.Dir = f.project
	output, err := cmd.CombinedOutput()
	require.Error(t, err, string(output))
	message := strings.ToLower(string(output))
	require.Contains(t, message, "angle a: coverage incomplete: missing")
	require.Contains(t, message, "angle b: coverage incomplete: missing")
	require.Contains(t, message, "candidate.go")
}
