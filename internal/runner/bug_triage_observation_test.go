package runner

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/trackerattempts"
	"github.com/jwwelbor/shark-task-manager/internal/workercontrol"
	"github.com/stretchr/testify/require"
)

// reportOnlyFixture holds the inputs shared by every report-only trial.
type reportOnlyFixture struct {
	root, parent, scopeRefs string
	// header is the report front matter, already bound to the rewritten angles.
	header, angleRef string
	oldDecisions     []byte
	identity         bugReviewIdentity
	packet           bugReviewDecisions
	planNotes        bugApprovalNotes
	planHistory      bugApprovalHistory
}

// Exercise current ingestion and a separately seeded QA history with two
// raw blockers whose reconciled decisions each require a host observation.
func testReportOnlyObservations(t *testing.T, root string, scope bugCandidateScope, originalReport string, originalAngles []byte, scopeRefs string, planNotes bugApprovalNotes, planHistory bugApprovalHistory) {
	t.Helper()
	fixture := reportOnlyFixture{root: root, parent: addReportOnlyParent(t, root), scopeRefs: scopeRefs, planNotes: planNotes, planHistory: planHistory,
		identity: bugReviewIdentity{scope.CandidateCommit, scope.CandidateTree, scope.DiffSHA256, scope.RepairPlanSHA256}}
	angles := fixture.addRawBlockers(t, scope, originalAngles)
	angleData := mustJSON(t, angles)
	fixture.angleRef = saveReviewArtifact(t, root, ".shark/triage-angles.json", "bug_review_angles", angleData)
	header, _, ok := strings.Cut(originalReport, "\n---\n")
	require.True(t, ok)
	header = strings.Replace(header, fmt.Sprintf("%x", sha256.Sum256(originalAngles)), fmt.Sprintf("%x", sha256.Sum256(angleData)), 1)
	fixture.header = strings.Replace(header, "**Verdict:** PASS", "**Verdict:** PASS-WITH-TRIAGE", 1)
	var err error
	fixture.oldDecisions, err = os.ReadFile(filepath.Join(root, ".shark/report.md.decisions.json"))
	require.NoError(t, err)

	for _, trial := range reportOnlyTrials() {
		t.Run(trial.name, func(t *testing.T) {
			fixture.runTrial(t, trial)
		})
	}
}

// addReportOnlyParent creates the parent checkout. Review artifacts live in the
// worker checkout. Only the parent run owns the action observation and gate
// history, including when QA replays them.
func addReportOnlyParent(t *testing.T, root string) string {
	t.Helper()
	parent := filepath.Join(t.TempDir(), "parent")
	out, err := exec.Command("git", "-C", root, "worktree", "add", "--detach", parent, "HEAD").CombinedOutput()
	require.NoError(t, err, string(out))
	planRun := filepath.Join(".shark", "runs", "approved-plan")
	require.NoError(t, os.CopyFS(filepath.Join(parent, planRun), os.DirFS(filepath.Join(root, planRun))))
	return parent
}

// addRawBlockers adds one raw blocker per angle, with its report-only decision.
func (f *reportOnlyFixture) addRawBlockers(t *testing.T, scope bugCandidateScope, originalAngles []byte) map[string]bugAngle {
	t.Helper()
	var angles map[string]bugAngle
	require.NoError(t, json.Unmarshal(originalAngles, &angles))
	f.packet = bugReviewDecisions{ReviewContractVersion: 2, CandidateIdentity: f.identity, ReviewedFiles: scope.ChangedFiles}
	for index, label := range []string{"a", "b"} {
		path := []string{"change.txt", "leaf.txt"}[index]
		raw := bugAngleFinding{Severity: "blocker", File: reviewGitPath(path), Line: 1, Rule: "STANDARD", Summary: "Label spelling", Diagnosis: "Claimed mandatory spelling",
			Impact: "reviewer would rewrite an accepted label", Evidence: "the style guide permits both spellings"}
		angle := angles[label]
		angle.Findings = []bugAngleFinding{raw}
		angles[label] = angle
		f.packet.Findings = append(f.packet.Findings, bugReviewDecision{
			Origin: mustJSON(t, label), Impact: raw.Impact, Evidence: raw.Evidence,
			FindingID: fmt.Sprintf("F-%d", index+1), File: raw.File, Line: raw.Line, Rule: raw.Rule,
			Summary: raw.Summary, Diagnosis: raw.Diagnosis, Severity: "non-blocker", Disposition: "report_only", Reason: "The guide permits both spellings.",
		})
	}
	return angles
}

func saveReviewArtifact(t *testing.T, project, path, kind string, data []byte) string {
	t.Helper()
	full := filepath.Join(project, path)
	require.NoError(t, os.MkdirAll(filepath.Dir(full), 0700))
	require.NoError(t, os.WriteFile(full, data, 0600))
	return fmt.Sprintf(`{"kind":%q,"pointer":%q,"summary":"sha256:%x"}`, kind, path, sha256.Sum256(data))
}

func passEnvelope(refs string) []byte {
	return []byte(fmt.Sprintf(`{"kind":"final","recommended_outcome":"pass","evidence":[%s],"gate_result":{"schema_version":1,"summary":"checked"}}`, refs))
}

func reportOnlyTrials() []triageObservationTrial {
	return []triageObservationTrial{
		{name: "observed-zeros"},
		{name: "qa-other-pointer"},
		{name: "qa-other-digest"},
		{name: "qa-extra-observation"},
		{name: "worker-copy-only", want: "open evidence"},
		{name: "other-parent-run", want: "original review run"},
		{name: "hyphenated-withdrawal"},
		{name: "omitted-hyphenated-observation", want: "missing report-only observation for F-2"},
		{"absent-edits", "edits", "omit", "F-1: report-only requires observed edits of zero"},
		{"null-edits", "edits", "null", "F-1: report-only requires observed edits of zero"},
		{"nonzero-edits", "edits", "one", "F-1: report-only requires observed edits of zero"},
		{"absent-writes", "tracker_writes", "omit", "F-1: report-only requires observed tracker_writes of zero"},
		{"null-writes", "tracker_writes", "null", "F-1: report-only requires observed tracker_writes of zero"},
		{"nonzero-writes", "tracker_writes", "one", "F-1: report-only requires observed tracker_writes of zero"},
		{name: "shared-decision-id", want: "duplicate review finding_id"},
		{name: "empty-decision-id", want: "requires a finding_id"},
		{name: "missing-peer", want: "missing report-only observation for F-2"},
		{name: "duplicated-observation", want: "duplicate report-only observation for F-1"},
	}
}

// reportOnlyRun is one trial's saved review artifacts.
type reportOnlyRun struct {
	reportOnlyFixture
	trial                    triageObservationTrial
	actions                  []map[string]any
	reviewID, observationRef string
	prior                    []byte
}

func (f reportOnlyFixture) runTrial(t *testing.T, trial triageObservationTrial) {
	t.Helper()
	decisions, actions := trial.packetAndActions(f.packet)
	decisionData := mustJSON(t, decisions)
	decisionRef := saveReviewArtifact(t, f.root, ".shark/"+trial.name+"/decisions.json", "bug_review_decisions", decisionData)
	bound := strings.Replace(f.header, fmt.Sprintf("%x", sha256.Sum256(f.oldDecisions)), fmt.Sprintf("%x", sha256.Sum256(decisionData)), 1)
	report := bound + "\n---\nScope: all changed files. Findings: F-1 at change.txt:1 and F-2 at leaf.txt:1 alleged a mandatory spelling. The guide permits both at each site. Both withdrawals are report-only. Verdict: PASS-WITH-TRIAGE.\n"
	reportRef := saveReviewArtifact(t, f.root, ".shark/"+trial.name+"/report.md", "bug_review_report", []byte(report))
	run := reportOnlyRun{reportOnlyFixture: f, trial: trial, actions: actions, reviewID: "observation-" + trial.name}
	run.observationRef = run.saveObservation(t, run.reviewID)
	sharedRefs := f.scopeRefs + "," + run.observationRef
	run.prior = passEnvelope(strings.Join([]string{sharedRefs, reportRef, f.angleRef, decisionRef}, ","))
	gates := []string{"code_review", "qa"}
	if trial.name == "observed-zeros" || trial.name == "qa-other-pointer" {
		gates = append(gates, "qa-blocked")
	}
	for _, entry := range gates {
		t.Run(entry, func(t *testing.T) {
			run.runGate(t, entry)
		})
	}
}

// observationFor builds a run's observation. Every route admits a report-only
// withdrawal only against its run's ledger, so each saved observation carries
// its own empty ledger.
func (r reportOnlyRun) observationFor(t *testing.T, runID string) []byte {
	t.Helper()
	emptyLedger := sha256.Sum256(nil)
	return mustJSON(t, map[string]any{"candidate_identity": r.identity, "observed_by": "parent", "actions": r.actions,
		"tracker_attempt_ledger": map[string]any{"run_id": runID, "sha256": fmt.Sprintf("%x", emptyLedger), "entries": 0}})
}

func (r reportOnlyRun) saveObservation(t *testing.T, runID string) string {
	t.Helper()
	project := r.parent
	switch r.trial.name {
	case "worker-copy-only":
		project = r.root
	case "other-parent-run":
		runID += "-other"
	}
	require.NoError(t, os.MkdirAll(filepath.Join(project, ".shark", "runs", runID), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(project, ".shark", "runs", runID, trackerattempts.LedgerName), nil, 0o600))
	return saveReviewArtifact(t, project, ".shark/runs/"+runID+"/parent-triage-observation.json", "bug_parent_triage_observation", r.observationFor(t, runID))
}

// reportOnlyGate is one gate entry's ingestion inputs.
type reportOnlyGate struct {
	gate, run, target string
	result            []byte
	blocked           bool
	notes             bugApprovalNotes
	history           bugApprovalHistory
}

func (r reportOnlyRun) runGate(t *testing.T, entry string) {
	t.Helper()
	in := reportOnlyGate{gate: entry, run: r.reviewID, target: "qa", result: r.prior, blocked: entry == "qa-blocked", notes: r.planNotes, history: r.planHistory}
	if in.blocked {
		in.gate = "qa"
	}
	if in.gate == "qa" {
		r.seedQA(t, &in)
	}
	r.ingestAndCheck(t, in)
}

// seedQA gives current ingestion its own operation directory. It seeds QA
// independently using copies of the original gate artifacts, and checks on
// cleanup that ingestion left the seed unchanged.
func (r reportOnlyRun) seedQA(t *testing.T, in *reportOnlyGate) {
	t.Helper()
	in.run, in.target = r.reviewID+"-qa", "resolved"
	if in.blocked {
		in.run += "-blocked"
	}
	seedID := in.run + "-prior"
	seedRef := r.saveObservation(t, seedID)
	seeded := []byte(strings.Replace(string(r.prior), r.observationRef, seedRef, 1))
	seedMaterialReviewAt(t, r.parent, r.root, seedID, seeded, &in.notes, &in.history)
	qaRefs := r.qaRefs(t, seedID, seedRef)
	in.result = passEnvelope(qaRefs)
	if in.blocked {
		in.target = "blocked"
		in.result = []byte(fmt.Sprintf(`{"kind":"final","recommended_outcome":"blocked","evidence":[%s],"gate_result":{"schema_version":1,"summary":"QA input unavailable","no_kickback_reason":"Missing external input"}}`, qaRefs))
	}
	t.Cleanup(func() { r.requireSeedUnchanged(t, seedID, seedRef, seeded) })
}

// qaRefs returns the evidence QA cites, altered as the trial requires.
func (r reportOnlyRun) qaRefs(t *testing.T, seedID, seedRef string) string {
	t.Helper()
	refs := r.scopeRefs + "," + seedRef
	switch r.trial.name {
	case "qa-other-pointer":
		return r.scopeRefs + "," + r.observationRef
	case "qa-other-digest":
		return strings.Replace(refs, fmt.Sprintf("%x", sha256.Sum256(r.observationFor(t, seedID))), strings.Repeat("0", 64), 1)
	case "qa-extra-observation":
		return refs + "," + r.observationRef
	}
	return refs
}

func (r reportOnlyRun) requireSeedUnchanged(t *testing.T, seedID, seedRef string, seeded []byte) {
	t.Helper()
	stored, exists, err := gaterun.ReadResult(filepath.Join(r.parent, ".shark/runs", seedID))
	require.NoError(t, err)
	require.True(t, exists)
	require.Equal(t, seeded, stored)
	var ref workercontrol.EvidenceRef
	require.NoError(t, json.Unmarshal([]byte(seedRef), &ref))
	source := r.parent
	if r.trial.name == "worker-copy-only" {
		source = r.root
	}
	after, err := os.ReadFile(filepath.Join(source, ref.Pointer))
	require.NoError(t, err)
	require.Equal(t, r.observationFor(t, filepath.Base(filepath.Dir(ref.Pointer))), after)
}

func (r reportOnlyRun) ingestAndCheck(t *testing.T, in reportOnlyGate) {
	t.Helper()
	passTarget := in.target
	if in.blocked {
		passTarget = "resolved"
	}
	status := &fakeTransitioner{status: map[string]string{"B001": in.gate}}
	written := &fakeNoteWriter{}
	coord := gatepersist.NewCoordinator(written, fakeNoteReader{}, fakeHistoryReader{}, fakeStatusValidator{valid: map[string]bool{in.target: true, in.gate: true}}, status, status, &fakeLeaseReleaser{}, status)
	coord.Admission = NewBugGateAdmission(in.notes, in.history)
	_, err := IngestGateResult(context.Background(), GateIngestRequest{
		ProjectRoot: r.parent, WorkingDir: r.root, RunID: in.run, Gate: in.gate, SourceStatus: in.gate, Coordinator: coord, EnvelopeBytes: in.result,
		EntityKey: "B001", EntityType: models.EntityTypeBug, Session: gatepersist.Session{ID: "parent"},
		Outcomes: map[string]string{"pass": passTarget, "blocked": "blocked"}, OutcomeRoles: map[string]gateresult.OutcomeRole{"pass": gateresult.RoleSuccess, "blocked": gateresult.RoleBlocked},
		ParentObservationInjected: in.gate == "code_review",
	})
	want := r.trial.want
	if in.gate == "qa" && strings.HasPrefix(r.trial.name, "qa-") {
		want = "bug_parent_triage_observation"
	}
	if want != "" {
		require.ErrorContains(t, err, want)
		require.Empty(t, written.notes)
		require.Equal(t, in.gate, status.status["B001"])
		return
	}
	require.NoError(t, err)
	requireReportOnlyNotes(t, written.notes, in.blocked)
	require.Equal(t, in.target, status.status["B001"])
	stored, exists, err := gaterun.ReadResult(filepath.Join(r.parent, ".shark/runs", in.run))
	require.NoError(t, err)
	require.True(t, exists)
	require.Equal(t, in.result, stored)
}

// requireReportOnlyNotes expects the gate summary alone, plus the
// no_kickback_reason note for the blocked entry (B097).
func requireReportOnlyNotes(t *testing.T, notes []fakeNote, blocked bool) {
	t.Helper()
	if !blocked {
		require.Len(t, notes, 1)
		return
	}
	require.Len(t, notes, 2)
	require.Equal(t, "[no_kickback_reason] Missing external input", notes[1].content)
	require.Contains(t, notes[1].metadata, `"record_kind":"no_kickback_reason"`)
}

type triageObservationTrial struct {
	name, field, mutation, want string
}

func (trial triageObservationTrial) packetAndActions(packet bugReviewDecisions) (bugReviewDecisions, []map[string]any) {
	decisions := packet
	decisions.Findings = append([]bugReviewDecision(nil), packet.Findings...)
	actions := []map[string]any{
		{"finding_id": "F-1", "action": "report_only", "edits": 0, "tracker_writes": 0, "tracker_attempts": 0},
		{"finding_id": "F-2", "action": "report_only", "edits": 0, "tracker_writes": 0, "tracker_attempts": 0},
	}
	switch trial.name {
	case "hyphenated-withdrawal", "omitted-hyphenated-observation":
		decisions.Findings[1].Disposition = "report-only"
		if trial.name == "omitted-hyphenated-observation" {
			actions = actions[:1]
		}
	case "shared-decision-id":
		decisions.Findings[1].FindingID = "F-1"
		actions = actions[:1]
	case "empty-decision-id":
		decisions.Findings[0].FindingID = ""
		actions[0]["finding_id"] = ""
	case "missing-peer":
		actions = actions[:1]
	case "duplicated-observation":
		actions[1] = actions[0]
	}
	switch trial.mutation {
	case "omit":
		delete(actions[0], trial.field)
	case "null":
		actions[0][trial.field] = nil
	case "one":
		actions[0][trial.field] = 1
	}
	return decisions, actions
}
