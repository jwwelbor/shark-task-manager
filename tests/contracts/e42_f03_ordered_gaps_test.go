package contracts

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/stretchr/testify/require"
)

func TestTC005AdmissionOrdersInvalidCarryAndMissingInspection(t *testing.T) {
	t.Parallel()
	tc005AdmissionRejection(t, "invalid")
}

func TestTC005AdmissionRejectsDuplicateAndOverlappingCarry(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"duplicate", "overlap"} {
		t.Run(mode, func(t *testing.T) { tc005AdmissionRejection(t, mode) })
	}
}

func TestTC005AdmissionReportsEveryPathForMissingReviewedFiles(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"missing-list", "missing-mixed", "missing-two-angles", "missing-angle", "invalid-path", "malformed-list"} {
		t.Run(mode, func(t *testing.T) { tc005AdmissionRejection(t, mode) })
	}
}

func tc005AdmissionRejection(t *testing.T, mode string) {
	f := prepareTC001CompleteReview(t)
	for _, name := range []string{"other.go", "impact.go"} {
		require.NoError(t, os.WriteFile(filepath.Join(f.project, name), []byte("package p\n"), 0600))
	}
	commitCC044Files(t, f.project, "other.go", "impact.go")
	tc004PauseWorkflow(t, f)
	f.shark("release", "B001", "--session", "fixture-session")
	require.NoError(t, os.WriteFile(filepath.Join(f.project, "candidate.go"), []byte("package p\n// first\n"), 0600))
	tools := t.TempDir()
	provider := filepath.Join(tools, "codex")
	require.NoError(t, os.WriteFile(provider, []byte(tc004Provider), 0700))
	paths := filepath.Join(t.TempDir(), "paths.json")
	require.NoError(t, os.WriteFile(paths, []byte(`["candidate.go","other.go","impact.go"]`), 0600))
	skill, err := filepath.Abs("../../skills/shark-rider/skills/deep-review")
	require.NoError(t, err)
	tc004RunProvider(t, f, tools, skill, paths, "", filepath.Join(t.TempDir(), "first.json"), "fail", "")
	firstDir, first := tc004FindCapture(t, f.project)
	t.Cleanup(func() { tc004RemoveSnapshot(f.project, first.CandidateRoot) })
	coverage, exists, err := gaterun.ReadReviewCoverage(firstDir)
	require.NoError(t, err)
	require.True(t, exists)
	f.shark("claim", "B001", "--session", "dev-session", "--by", "test")
	f.write("pass")
	f.shark("run", "B001", "--apply-result", f.resultPath, "--run-id", "ordered-dev", "--session", "dev-session")
	f.shark("release", "B001", "--session", "dev-session")
	require.NoError(t, os.WriteFile(filepath.Join(f.project, "candidate.go"), []byte("package p\n// second\n"), 0600))
	units := tc004SiblingManifest(t, first, coverage)
	mutation, expected := tc005InvalidPacket(mode)
	malicious := strings.Replace(tc004Provider, "angle,decision=encode(angles),encode(decisions)", mutation, 1)
	require.NoError(t, os.WriteFile(provider, []byte(malicious), 0700))
	result := filepath.Join(t.TempDir(), "result.json")
	cmd := exec.Command(f.binary, "run", "B001", "--harness", "codex", "--candidate-paths-file", paths, "--review-units-file", units, "--db", f.dbPath, "--json")
	cmd.Dir = f.project
	cmd.Env = append(os.Environ(), "PATH="+tools+string(os.PathListSeparator)+os.Getenv("PATH"), "DEEP_REVIEW_SKILL_DIR="+skill, "TC004_SOURCE="+f.project, "TC004_RESULT="+result, "TC004_OUTCOME=pass", "TC004_DRIFT=no")
	out, _ := cmd.CombinedOutput()
	secondDir, second := tc004FindCapture(t, f.project, first.RunID)
	t.Cleanup(func() { tc004RemoveSnapshot(f.project, second.CandidateRoot) })
	tc005AssertOrderedRejection(t, f, result, secondDir, second, out, expected)
	tc005RecoverOrderedGap(t, f, provider, tools, skill, paths, units, first, second)

}

func tc005InvalidPacket(mode string) (string, string) {
	end := "\nangle,decision=encode(angles),encode(decisions)"
	switch mode {
	case "missing-list":
		return "del angles['a']['reviewed_files']; angles['a']['carried_units']=[]" + end, "angle a: coverage incomplete: missing \"candidate.go\"\nangle a: coverage incomplete: missing \"docs/plan/bugs/B001.repair-plan.md\"\nangle a: coverage incomplete: missing \"impact.go\"\nangle a: coverage incomplete: missing \"other.go\"\nangle a: reviewed_files missing"
	case "missing-mixed":
		return "del angles['a']['reviewed_files']" + end, "angle a: coverage incomplete: missing \"candidate.go\"\nangle a: coverage incomplete: missing \"docs/plan/bugs/B001.repair-plan.md\"\nangle a: coverage incomplete: missing \"impact.go\"\nangle a: reviewed_files missing"
	case "missing-two-angles":
		return "del angles['a']['reviewed_files']; del angles['b']['reviewed_files']" + end, "angle a: coverage incomplete: missing \"candidate.go\"\nangle b: coverage incomplete: missing \"candidate.go\"\nangle a: coverage incomplete: missing \"docs/plan/bugs/B001.repair-plan.md\"\nangle b: coverage incomplete: missing \"docs/plan/bugs/B001.repair-plan.md\"\nangle a: coverage incomplete: missing \"impact.go\"\nangle b: coverage incomplete: missing \"impact.go\"\nangle a: reviewed_files missing\nangle b: reviewed_files missing"
	case "missing-angle":
		return "del angles['c']; del angles['a']['reviewed_files']" + end, "angle c: coverage incomplete: missing \"candidate.go\"\nangle a: coverage incomplete: missing \"candidate.go\"\nangle c: coverage incomplete: missing \"docs/plan/bugs/B001.repair-plan.md\"\nangle a: coverage incomplete: missing \"docs/plan/bugs/B001.repair-plan.md\"\nangle c: coverage incomplete: missing \"impact.go\"\nangle a: coverage incomplete: missing \"impact.go\"\nangle c: coverage incomplete: missing \"other.go\"\nsix angle results are required\nangle a: reviewed_files missing"
	case "invalid-path":
		return "angles['a']['reviewed_files']=['../x']; angles['a']['carried_units']=[]" + end, "angle a: coverage incomplete: missing \"candidate.go\"\nangle a: coverage incomplete: missing \"docs/plan/bugs/B001.repair-plan.md\"\nangle a: coverage incomplete: missing \"impact.go\"\nangle a: coverage incomplete: missing \"other.go\"\nangle a: unreadable reviewed_files: invalid repository-relative Git path \"../x\"\nangle a: reviewed_files missing"
	case "malformed-list":
		return "angles['a']['reviewed_files']='candidate.go'" + end, "angle a: coverage incomplete: missing \"candidate.go\"\nangle a: coverage incomplete: missing \"docs/plan/bugs/B001.repair-plan.md\"\nangle a: coverage incomplete: missing \"impact.go\"\nangle a: unreadable reviewed_files: json: cannot unmarshal string into Go value of type []json.RawMessage\nangle a: reviewed_files missing"
	case "duplicate":
		return "angles['a']['carried_units'].append(angles['a']['carried_units'][0])" + end, `angle a: carried unit "other.go" is duplicated`
	case "overlap":
		return "angles['a']['reviewed_files'].append('other.go')" + end, `angle a: path "other.go" is both fresh and carried`
	default:
		return "angles['b']['reviewed_files'].remove('candidate.go')\nangles['a']['carried_units'][0]['predecessor_operation_digest']='0'*64" + end, "angle b: coverage incomplete: missing \"candidate.go\"\nangle a: carried unit \"other.go\": carried unit predecessor differs from parent capture"
	}
}

func tc005RecoverOrderedGap(t *testing.T, f *bugPlanApprovalFixture, provider, tools, skill, paths, units string, first, second *gaterun.CaptureReceipt) {
	t.Helper()
	f.shark("release", "B001", "--session", second.SessionID)
	require.NoError(t, os.WriteFile(provider, []byte(tc004Provider), 0700))
	recoveredResult := filepath.Join(t.TempDir(), "recovered.json")
	tc004RunProvider(t, f, tools, skill, paths, units, recoveredResult, "pass", filepath.Join(t.TempDir(), "recovered-preview.json"))
	_, recovered := tc004FindCapture(t, f.project, first.RunID, second.RunID)
	t.Cleanup(func() { tc004RemoveSnapshot(f.project, recovered.CandidateRoot) })
	f.shark("claim", "B001", "--session", "recovered-qa", "--by", "test")
	qa := exec.Command(f.binary, "run", "B001", "--apply-result", recoveredResult, "--run-id", "recovered-qa", "--session", "recovered-qa", "--workdir", recovered.CandidateRoot, "--db", f.dbPath, "--json")
	qa.Dir = f.project
	output, err := qa.CombinedOutput()
	require.NoError(t, err, string(output))
}

func tc005AssertOrderedRejection(t *testing.T, f *bugPlanApprovalFixture, result, secondDir string, second *gaterun.CaptureReceipt, out []byte, expected string) {
	t.Helper()
	state, applied, err := gaterun.LoadOperationState(secondDir)
	require.NoError(t, err)
	require.False(t, applied && state.PersistenceState == gaterun.PersistenceStateTransitioned, string(out))
	_, exists, err := gaterun.ReadReviewCoverage(secondDir)
	require.NoError(t, err)
	require.False(t, exists, "invalid admission must not persist partial coverage")
	f.shark("claim", "B001", "--session", second.SessionID, "--by", "test")
	retry := exec.Command(f.binary, "run", "B001", "--apply-result", result, "--run-id", second.RunID, "--session", second.SessionID, "--workdir", second.CandidateRoot, "--db", f.dbPath, "--json")
	retry.Dir = f.project
	detail, retryErr := retry.CombinedOutput()
	require.Error(t, retryErr, string(detail))
	var response struct {
		Message string `json:"message"`
	}
	require.NoError(t, json.Unmarshal(detail, &response), string(detail))
	require.Equal(t, "apply-result ingestion failed: gate ingestion: persist gate_result: gatepersist: admission rejected: "+expected, response.Message)
	_, exists, err = gaterun.ReadReviewCoverage(secondDir)
	require.NoError(t, err)
	require.False(t, exists, "replaying invalid evidence must not persist coverage")
}
