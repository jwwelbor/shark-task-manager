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
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/stretchr/testify/require"
)

// creditFixture models B01: two independent leaves reviewed in round A, then a
// successor C that edits only leaf-b. Leaf-a may be credited from A's receipt.
type creditFixture struct {
	t        *testing.T
	root     string
	scope    bugCandidateScope
	predID   bugReviewIdentity
	notes    bugApprovalNotes
	history  bugApprovalHistory
	run      string
	digest   string
	delta    bugSuccessorDelta
	predTree string
	seq      int
}

func newCreditFixture(t *testing.T, mutate func(*creditFixture, func(args ...string) string)) *creditFixture {
	t.Helper()
	root := t.TempDir()
	git := func(args ...string) string {
		out, err := exec.Command("git", append([]string{"-C", root}, args...)...).CombinedOutput()
		require.NoError(t, err, string(out))
		return strings.TrimSpace(string(out))
	}
	git("init", "-b", "main")
	git("config", "user.name", "T")
	git("config", "user.email", "t@example.com")
	git("config", "commit.gpgsign", "false")
	write := func(name, body string) {
		require.NoError(t, os.WriteFile(filepath.Join(root, name), []byte(body), 0600))
	}
	write("leaf-a.md", "base a\n")
	write("leaf-b.md", "base b\n")
	write("lib.go", "package lib\n")
	git("add", ".")
	git("commit", "-m", "base")
	base := git("rev-parse", "HEAD")
	write("leaf-a.md", "round A a\n")
	write("leaf-b.md", "round A b\n")
	git("commit", "-am", "A")
	f := &creditFixture{t: t, root: root, run: "review-a"}
	predCommit, predTree := git("rev-parse", "HEAD"), git("rev-parse", "HEAD^{tree}")
	write("leaf-b.md", "successor b\n")
	if mutate != nil {
		mutate(f, git)
	}
	git("commit", "-am", "C")
	f.scope = bugCandidateScope{BaseCommit: base, CandidateCommit: git("rev-parse", "HEAD"), CandidateTree: git("rev-parse", "HEAD^{tree}"),
		DiffSHA256: "dc", RepairPlanSHA256: "pc", ChangedFiles: reviewGitPaths{"leaf-a.md", "leaf-b.md"}}
	f.delta = bugSuccessorDelta{PredecessorCommit: predCommit, PredecessorTree: predTree, ChangedFiles: reviewGitPaths{"leaf-b.md"}}
	raw, err := json.Marshal(f.delta)
	require.NoError(t, err)
	f.scope.SuccessorDelta = raw
	f.predID = bugReviewIdentity{predCommit, predTree, "da", "pa"}
	f.predTree = predTree
	f.seedPredecessor(nil)
	return f
}

func (f *creditFixture) seedPredecessor(edit func(map[string]bugAngle)) {
	t := f.t
	f.seq++
	f.run = fmt.Sprintf("review-a-%d", f.seq)
	predScope := bugCandidateScope{BaseCommit: f.scope.BaseCommit, CandidateCommit: f.predID.Commit, CandidateTree: f.predID.Tree, DiffSHA256: "da", RepairPlanSHA256: "pa", ChangedFiles: reviewGitPaths{"leaf-a.md", "leaf-b.md"}}
	angles := map[string]bugAngle{}
	for _, name := range []string{"a", "b", "c", "d", "e", "f"} {
		angles[name] = bugAngle{CandidateIdentity: f.predID, ReviewedFiles: reviewGitPaths{"leaf-a.md", "leaf-b.md"}, Findings: []bugAngleFinding{}}
	}
	if edit != nil {
		edit(angles)
	}
	save := func(name, kind string, v any) string {
		data, err := json.Marshal(v)
		require.NoError(t, err)
		require.NoError(t, os.MkdirAll(filepath.Join(f.root, ".shark"), 0700))
		require.NoError(t, os.WriteFile(filepath.Join(f.root, ".shark", name), data, 0600))
		return fmt.Sprintf(`{"kind":%q,"pointer":".shark/%s","summary":"sha256:%x"}`, kind, name, sha256.Sum256(data))
	}
	refs := save("pred-scope.json", "bug_review_scope", predScope) + "," + save("pred-angles.json", "bug_review_angles", angles)
	result := []byte(fmt.Sprintf(`{"kind":"final","recommended_outcome":"pass","evidence":[%s],"gate_result":{"schema_version":1,"summary":"checked"}}`, refs))
	f.notes, f.history = bugApprovalNotes{}, bugApprovalHistory{}
	seedMaterialReviewAt(t, f.root, "", f.run, result, &f.notes, &f.history)
	var meta bugApprovalNote
	require.NoError(t, json.Unmarshal([]byte(*f.notes.items[0].Metadata), &meta))
	f.digest = meta.Digest
}

func (f *creditFixture) packet(edit func(*bugAngle)) []byte {
	unit := bugCarriedUnit{Version: 1, Path: "leaf-a.md", Obligation: "file_local", Inputs: reviewGitPaths{}, DynamicLookup: new(bool),
		PredecessorCommit: f.delta.PredecessorCommit, PredecessorRun: f.run, PredecessorOperation: f.digest}
	angles := map[string]bugAngle{}
	id := bugReviewIdentity{f.scope.CandidateCommit, f.scope.CandidateTree, f.scope.DiffSHA256, f.scope.RepairPlanSHA256}
	for _, name := range []string{"a", "b", "c", "d", "e", "f"} {
		angle := bugAngle{CandidateIdentity: id, ReviewedFiles: reviewGitPaths{"leaf-b.md"}, Findings: []bugAngleFinding{}, CarriedUnits: []bugCarriedUnit{unit}, CrossFileFresh: true}
		if edit != nil {
			edit(&angle)
		}
		angles[name] = angle
	}
	data, err := json.Marshal(angles)
	require.NoError(f.t, err)
	return data
}

func (f *creditFixture) check(packet []byte, credit *bugCredit) error {
	req := f.fixtureCurrentCapture(packet)
	var angles map[string]bugAngle
	require.NoError(f.t, json.Unmarshal(packet, &angles))
	var units []bugCarriedUnit
	for _, angle := range angles {
		units = append(units, angle.CarriedUnits...)
	}
	return validateBugReviewAnglesWith(packet, f.scope, &bugReviewDecisionIndex{byFinding: map[bugFindingKey]bugReviewDecision{}}, "PASS", credit.verifier(context.Background(), req, f.scope, units))
}

// acceptSuccessor records the accepted successor review at history id, with its
// summary note, and returns the credit that replays it at QA.
func (f *creditFixture) acceptSuccessor(id, noteID int64) *bugCredit {
	digest := strings.Repeat("d", 64)
	metadata := fmt.Sprintf(`{"gate":"code_review","outcome_key":"pass","run_id":"accepted","operation_digest":%q}`, digest)
	from, reason := "code_review", gatepersist.BoundTransitionReason("code_review", "pass", "accepted", digest)
	f.notes.items = append(f.notes.items, &models.EntityNote{ID: noteID, NoteType: models.NoteType("review"), Metadata: &metadata})
	f.history.items = append(f.history.items, &models.EntityHistory{ID: id, FromStatus: &from, ToStatus: "qa", Notes: &reason})
	return f.credit(id)
}

func (f *creditFixture) credit(endID int64) *bugCredit {
	return &bugCredit{notes: f.notes, history: f.history, normalize: func(s string) string { return s }, resolve: defaultBugSuccessTarget, route: fixtureBugRoute, endID: endID}
}

// fixtureBugRoute mirrors the shipped bug workflow routes the fixtures record.
func fixtureBugRoute(gate, outcome string) (string, gateresult.OutcomeRole, bool) {
	if target, ok := defaultBugSuccessTarget(gate, outcome); ok && outcome == "pass" {
		return target, gateresult.RoleSuccess, true
	}
	if outcome == "fail" {
		return "development", gateresult.RoleRouteRework, true
	}
	return "", "", false
}

func TestBugCarriedCreditRequiresVerifiedPredecessorAndUnchangedLeaf(t *testing.T) {
	f := newCreditFixture(t, nil)
	// B01 positive: leaf-a is credited, leaf-b and cross-file work are fresh.
	require.NoError(t, f.check(f.packet(nil), f.credit(0)))
	// Counterfactual: without parent history readers the same packet cannot fund credit.
	require.ErrorContains(t, f.check(f.packet(nil), nil), "unavailable")
	// Legacy full-manifest packets are unaffected.
	require.NoError(t, f.check(f.packet(func(a *bugAngle) { a.CarriedUnits, a.ReviewedFiles = nil, reviewGitPaths{"leaf-a.md", "leaf-b.md"} }), nil))

	forged := f.packet(func(a *bugAngle) { a.CarriedUnits[0].PredecessorOperation = strings.Repeat("0", 64) })
	require.ErrorContains(t, f.check(forged, f.credit(0)), "not a parent-applied")
	require.ErrorContains(t, f.check(f.packet(func(a *bugAngle) { a.CrossFileFresh = false }), f.credit(0)), "cross-file")
	require.ErrorContains(t, f.check(f.packet(func(a *bugAngle) { a.CarriedUnits[0].Path = "leaf-b.md"; a.ReviewedFiles = reviewGitPaths{"leaf-a.md"} }), f.credit(0)), "changed since the predecessor")
	require.ErrorContains(t, f.check(f.packet(func(a *bugAngle) { a.CarriedUnits[0].Inputs = reviewGitPaths{"leaf-b.md"} }), f.credit(0)), "declared input")
	require.ErrorContains(t, f.check(f.packet(func(a *bugAngle) { *a.CarriedUnits[0].DynamicLookup = true }), f.credit(0)), "closed input list")
}

func TestTC005ReviewReportsAllFreshAndCarriedCoverageGaps(t *testing.T) {
	f := newCreditFixture(t, nil)
	var angles map[string]bugAngle
	require.NoError(t, json.Unmarshal(f.packet(nil), &angles))
	a := angles["a"]
	a.ReviewedFiles = reviewGitPaths{}
	angles["a"] = a
	packet, err := json.Marshal(angles)
	require.NoError(t, err)
	verify := func(angle string, _ bugCarriedUnit) error {
		if angle == "b" {
			return fmt.Errorf("predecessor unavailable")
		}
		return nil
	}
	err = validateBugReviewAnglesWith(packet, f.scope, &bugReviewDecisionIndex{byFinding: map[bugFindingKey]bugReviewDecision{}}, "PASS", verify)
	require.ErrorContains(t, err, "angle a: coverage incomplete: missing")
	require.ErrorContains(t, err, "leaf-b.md")
	require.ErrorContains(t, err, "angle b: carried unit")
	require.ErrorContains(t, err, "leaf-a.md")
	require.ErrorContains(t, err, "predecessor unavailable")
	require.Less(t, strings.Index(err.Error(), "angle b: carried unit"), strings.Index(err.Error(), "angle a: coverage incomplete"))
}

func TestBugCarriedCreditRejectsInterruptedHistoryAndUndeclaredTreeChange(t *testing.T) {
	f := newCreditFixture(t, nil)
	reject := fmt.Sprintf("gate qa outcome fail run r2 operation %s", strings.Repeat("a", 64))
	gate := "qa"
	f.history.items = append(f.history.items, &models.EntityHistory{ID: 4, FromStatus: &gate, ToStatus: "development", Notes: &reject})
	require.ErrorContains(t, f.check(f.packet(nil), f.credit(0)), "rejection or forced")
	// At QA replay the interval ends at the accepted successor, so a later entry is outside it.
	require.NoError(t, f.check(f.packet(nil), f.acceptSuccessor(3, 3)))

	// The captured delta omits leaf-a although it differs between the two trees.
	drift := newCreditFixture(t, func(d *creditFixture, _ func(...string) string) {
		require.NoError(t, os.WriteFile(filepath.Join(d.root, "leaf-a.md"), []byte("silent edit\n"), 0600))
	})
	require.ErrorContains(t, drift.check(drift.packet(nil), drift.credit(0)), "differs between")
}

func TestBugCarriedCreditRejectsRecursiveAndUninspectedPredecessor(t *testing.T) {
	f := newCreditFixture(t, nil)
	f.seedPredecessor(func(angles map[string]bugAngle) {
		a := angles["a"]
		a.ReviewedFiles = reviewGitPaths{"leaf-b.md"}
		angles["a"] = a
	})
	require.ErrorContains(t, f.check(f.packet(nil), f.credit(0)), "no direct inspection")
	f.seedPredecessor(func(angles map[string]bugAngle) {
		a := angles["a"]
		a.CarriedUnits = f.packetUnits()
		angles["a"] = a
	})
	require.ErrorContains(t, f.check(f.packet(nil), f.credit(0)), "recursive")
}

func (f *creditFixture) packetUnits() []bugCarriedUnit {
	return []bugCarriedUnit{{Path: "leaf-a.md", Inputs: reviewGitPaths{}}}
}

func TestBugCarriedCreditSharedFixtureShapes(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "skills", "shark-rider", "skills", "deep-review", "scripts", "testdata", "credit_cases.json"))
	require.NoError(t, err)
	var doc struct {
		ChangedFiles   reviewGitPaths  `json:"changed_files"`
		SuccessorDelta json.RawMessage `json:"successor_delta"`
		Cases          []struct {
			Name     string          `json:"name"`
			ErrorKey *string         `json:"error_key"`
			Angle    json.RawMessage `json:"angle"`
		} `json:"cases"`
	}
	require.NoError(t, json.Unmarshal(data, &doc))
	messages := map[string]string{
		"cross_file": "fresh cross-file", "closed_inputs": "closed input list", "version": "credit version",
		"identity": "predecessor identity", "path": "changed since the predecessor", "input": "declared input",
		"duplicate": "duplicated", "overlap": "both fresh and carried", "missing": "coverage incomplete",
	}
	scope := bugCandidateScope{ChangedFiles: doc.ChangedFiles, SuccessorDelta: doc.SuccessorDelta}
	accept := func(string, bugCarriedUnit) error { return nil }
	for _, c := range doc.Cases {
		t.Run(c.Name, func(t *testing.T) {
			var angle bugAngle
			require.NoError(t, json.Unmarshal(c.Angle, &angle))
			err := checkBugAngleCoverage("a", angle, scope, accept)
			if c.ErrorKey == nil {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, messages[*c.ErrorKey])
		})
	}
}

// seedCreditedSuccessor files an accepted six-angle review of the successor
// whose angles carry leaf-a from the seeded predecessor, then returns the QA
// request that replays it. History ids: predecessor 2, successor successorID.
func (f *creditFixture) seedCreditedSuccessor(successorID int, packet []byte) gatepersist.Request {
	t := f.t
	scopeData, err := json.Marshal(f.scope)
	require.NoError(t, err)
	decisions := []byte(`{"candidate_identity":` + string(mustJSON(t, bugReviewIdentity{f.scope.CandidateCommit, f.scope.CandidateTree, f.scope.DiffSHA256, f.scope.RepairPlanSHA256})) + `,"findings":[]}`)
	hash := func(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }
	report := strings.Join([]string{
		"# Overall Code Review", "",
		"**Runner metadata:** `runner_mode=canonical-six-angle` `specialists_completed=6` `consolidator_completed=True`",
		"**Base commit:** `" + f.scope.BaseCommit + "`",
		"**Candidate:** `" + f.scope.CandidateCommit + "` · **Tree:** `" + f.scope.CandidateTree + "` · **Diff SHA-256:** `" + f.scope.DiffSHA256 + "`",
		"**Repair plan SHA-256:** `" + f.scope.RepairPlanSHA256 + "`",
		"**Retained scope SHA-256:** `" + hash(scopeData) + "`",
		"**Review decisions SHA-256:** `" + hash(decisions) + "` · **Angle results SHA-256:** `" + hash(packet) + "`",
		"**Verdict:** PASS", "", "---", "",
		"Scope: every changed file and its callers were inspected, leaf-a by credit. Findings: none remain. VERDICT: PASS",
	}, "\n") + "\n"
	ref := func(name, kind string, data []byte) string {
		require.NoError(t, os.WriteFile(filepath.Join(f.root, ".shark", name), data, 0600))
		return fmt.Sprintf(`{"kind":%q,"pointer":".shark/%s","summary":"sha256:%x"}`, kind, name, sha256.Sum256(data))
	}
	scopeRef := ref("succ-scope.json", "bug_review_scope", scopeData)
	refs := strings.Join([]string{scopeRef, ref("succ-report.md", "bug_review_report", []byte(report)),
		ref("succ-angles.json", "bug_review_angles", packet), ref("succ-decisions.json", "bug_review_decisions", decisions)}, ",")
	result := []byte(fmt.Sprintf(`{"kind":"final","recommended_outcome":"pass","evidence":[%s],"gate_result":{"schema_version":1,"summary":"checked"}}`, refs))
	seedMaterialReviewAt(t, f.root, "", "review-c", result, &f.notes, &f.history)
	f.notes.items[len(f.notes.items)-1].ID = int64(successorID)
	f.history.items[len(f.history.items)-1].ID = int64(successorID)
	qa := []byte(fmt.Sprintf(`{"kind":"final","recommended_outcome":"pass","evidence":[%s],"gate_result":{"schema_version":1,"summary":"qa"}}`, scopeRef))
	return gatepersist.Request{EntityKey: "B001", EntityType: models.EntityTypeBug, Gate: "qa", SourceStatus: "qa", Role: gateresult.RoleSuccess,
		RunDir: filepath.Join(f.root, ".shark", "runs", "qa-run"), RunID: "qa-run", EnvelopeJSON: qa}
}

func (f *creditFixture) replayAtQA(req gatepersist.Request) error {
	return verifyBugPriorGate(context.Background(), req, f.notes, f.history, bugPriorSpec{"code_review", "bug_review_scope"}, func(s string) string { return s }, defaultBugSuccessTarget)
}

// TestBugQAReplayRechecksCreditedSuccessorAtItsOwnInterval drives the QA gate's
// prior-review verification (verifyBugPriorGate, the production caller of
// compareBugApprovalEvidence) with separate review and QA run ids. The credited
// leaf must be re-verified there, independent of the successor's declaration.
func TestBugQAReplayRechecksCreditedSuccessorAtItsOwnInterval(t *testing.T) {
	// Positive: predecessor review-a-1 (id 2), accepted successor review-c (id 3), QA qa-run.
	f := newCreditFixture(t, nil)
	req := f.seedCreditedSuccessor(3, f.packet(nil))
	require.NoError(t, f.replayAtQA(req))

	gate, reject := "qa", fmt.Sprintf("gate qa outcome fail run r2 operation %s", strings.Repeat("a", 64))

	// Interrupted interval: a rejection between predecessor and accepted successor invalidates the credit at QA.
	g := newCreditFixture(t, nil)
	req = g.seedCreditedSuccessor(4, g.packet(nil))
	g.history.items = append(g.history.items, &models.EntityHistory{ID: 3, FromStatus: &gate, ToStatus: "development", Notes: &reject})
	require.ErrorContains(t, g.replayAtQA(req), "rejection or forced")

	// Forged credit survives the writer and the first review's file hashes but not the replay.
	h := newCreditFixture(t, nil)
	forged := h.packet(func(a *bugAngle) { a.CarriedUnits[0].PredecessorOperation = strings.Repeat("0", 64) })
	req = h.seedCreditedSuccessor(3, forged)
	require.ErrorContains(t, h.replayAtQA(req), "not a parent-applied")
}
