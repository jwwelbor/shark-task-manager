package contracts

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

	"github.com/jwwelbor/shark-task-manager/internal/db"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/stretchr/testify/require"
)

type tc005SuccessorOnlyShape struct {
	name, targetPath string
	setupPred        func(*testing.T, *tc004Lifecycle)
	setupSucc        func(*testing.T, *tc004Lifecycle)
}

func tc005SuccessorOnlyShapes() []tc005SuccessorOnlyShape {
	return []tc005SuccessorOnlyShape{
		{
			name:       "tracked-restoration",
			targetPath: "go.mod",
			setupPred: func(t *testing.T, x *tc004Lifecycle) {
				require.NoError(t, os.WriteFile(filepath.Join(x.f.project, "go.mod"), []byte("module example.com/test\n// edited in pred\n"), 0600))
				commitCC044Files(t, x.f.project, "go.mod")
				require.NoError(t, os.WriteFile(x.paths, []byte(`["candidate.go","other.go","impact.go","go.mod"]`), 0600))
			},
			setupSucc: func(t *testing.T, x *tc004Lifecycle) {
				restore := exec.Command("git", "-C", x.f.project, "checkout", x.f.baseline, "--", "go.mod")
				out, err := restore.CombinedOutput()
				require.NoError(t, err, string(out))
				commitCC044Files(t, x.f.project, "go.mod")
				require.NoError(t, os.WriteFile(x.paths, []byte(`["candidate.go","other.go","impact.go"]`), 0600))
			},
		},
		{
			name:       "predecessor-only-deletion",
			targetPath: "temp.go",
			setupPred: func(t *testing.T, x *tc004Lifecycle) {
				require.NoError(t, os.WriteFile(filepath.Join(x.f.project, "temp.go"), []byte("package p\n// temp\n"), 0600))
				commitCC044Files(t, x.f.project, "temp.go")
				require.NoError(t, os.WriteFile(x.paths, []byte(`["candidate.go","other.go","impact.go","temp.go"]`), 0600))
			},
			setupSucc: func(t *testing.T, x *tc004Lifecycle) {
				tc007CommitRemoval(t, x.f.project, "rm", "temp.go")
				require.NoError(t, os.WriteFile(x.paths, []byte(`["candidate.go","other.go","impact.go"]`), 0600))
			},
		},
		{
			name:       "rename-away",
			targetPath: "pre_temp.go",
			setupPred: func(t *testing.T, x *tc004Lifecycle) {
				content := "package p\n// pred line 1\n// pred line 2\n// pred line 3\nfunc predTemp() {}\n"
				require.NoError(t, os.WriteFile(filepath.Join(x.f.project, "pre_temp.go"), []byte(content), 0600))
				commitCC044Files(t, x.f.project, "pre_temp.go")
				require.NoError(t, os.WriteFile(x.paths, []byte(`["candidate.go","other.go","impact.go","pre_temp.go"]`), 0600))
			},
			setupSucc: func(t *testing.T, x *tc004Lifecycle) {
				tc007CommitRemoval(t, x.f.project, "mv", "pre_temp.go", "moved_temp.go")
				require.NoError(t, os.WriteFile(filepath.Join(x.f.project, "moved_temp.go"), []byte("package moved\nfunc Replacement() int { return 42 }\n"), 0600))
				commitCC044Files(t, x.f.project, "moved_temp.go")
				require.NoError(t, os.WriteFile(x.paths, []byte(`["candidate.go","other.go","impact.go","moved_temp.go"]`), 0600))
			},
		},
	}
}

func TestE42F03_SuccessorOnlyPathShapesRequireFreshNativeAndParentCoverage(t *testing.T) {
	t.Parallel()
	for _, shape := range tc005SuccessorOnlyShapes() {
		for _, covered := range []string{"all", "only-angle-a", "none"} {
			if shape.name != "predecessor-only-deletion" && covered == "only-angle-a" {
				continue
			}
			t.Run(shape.name+"/"+covered, func(t *testing.T) {
				t.Parallel()
				runTC005SuccessorOnlyShapeCase(t, shape, covered)
			})
		}
	}
}

func runTC005SuccessorOnlyShapeCase(t *testing.T, shape tc005SuccessorOnlyShape, covered string) {
	t.Helper()
	x := tc004NewLifecycle(t)
	shape.setupPred(t, x)
	seed, credit := x.run(t, "first", "fail", nil)
	x.develop(t, "succ-dev")
	shape.setupSucc(t, x)
	require.NoError(t, os.WriteFile(filepath.Join(x.f.project, "candidate.go"), []byte("package p\n// successor\n"), 0600))
	installTC005NativeWriterProvider(t, x, covered, shape.targetPath)
	units := x.unitManifest(t, seed, credit, "other.go")
	if covered == "all" {
		assertTC005SuccessorOnlyPositiveControl(t, x, shape.targetPath, units)
		return
	}
	assertTC005SuccessorOnlyOmissionRejected(t, x, shape.targetPath, covered, units)
}

func assertTC005SuccessorOnlyPositiveControl(t *testing.T, x *tc004Lifecycle, targetPath string, units []byte) {
	t.Helper()
	second, _ := x.run(t, "second", "pass", units)
	var parsed struct {
		FreshCount         int      `json:"fresh_count"`
		CarriedCount       int      `json:"carried_count"`
		SuccessorOnlyPaths []string `json:"successor_only_paths"`
		SuccessorOnlyCount int      `json:"successor_only_count"`
	}
	raw, err := os.ReadFile(x.rounds["second"].preview)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(raw, &parsed))
	require.Equal(t, 1, parsed.CarriedCount)
	require.Equal(t, []string{targetPath}, parsed.SuccessorOnlyPaths)
	require.Equal(t, 1, parsed.SuccessorOnlyCount)
	require.NotEmpty(t, second.RunID)
	tc002ApplyQA(t, x, "second", "pass", "qa-pass")
}

func assertTC005SuccessorOnlyOmissionRejected(t *testing.T, x *tc004Lifecycle, targetPath, covered string, units []byte) {
	t.Helper()
	unitsFile := filepath.Join(t.TempDir(), "units.json")
	require.NoError(t, os.WriteFile(unitsFile, units, 0600))
	result := filepath.Join(t.TempDir(), "incomplete.json")
	cmd := exec.Command(x.f.binary, "run", "B001", "--harness", "codex", "--candidate-paths-file", x.paths, "--review-units-file", unitsFile, "--db", x.f.dbPath, "--json")
	cmd.Dir = x.f.project
	cmd.Env = append(os.Environ(), "PATH="+x.tools+string(os.PathListSeparator)+os.Getenv("PATH"), "DEEP_REVIEW_SKILL_DIR="+x.skill, "TC004_SOURCE="+x.f.project, "TC004_RESULT="+result, "TC004_OUTCOME=pass", "TC004_DRIFT=no", "TC005_OMIT_TARGET=yes")
	out, _ := cmd.CombinedOutput()
	secondDir, second := tc004FindCapture(t, x.f.project, x.runs...)
	t.Cleanup(func() { tc004RemoveSnapshot(x.f.project, second.CandidateRoot) })
	state, exists, err := gaterun.LoadOperationState(secondDir)
	require.NoError(t, err)
	require.False(t, exists && state.PersistenceState == gaterun.PersistenceStateTransitioned, string(out))

	x.f.shark("claim", "B001", "--session", second.SessionID, "--by", "test")
	forged := tc005ForgeMissingSuccessorOnlyEnvelope(t, x.f, second, covered, targetPath, "pass")
	apply := exec.Command(x.f.binary, "run", "B001", "--apply-result", forged, "--run-id", second.RunID, "--session", second.SessionID, "--workdir", second.CandidateRoot, "--db", x.f.dbPath, "--json")
	apply.Dir = x.f.project
	detail, applyErr := apply.CombinedOutput()
	require.Error(t, applyErr, string(detail))
	var response struct {
		Message string `json:"message"`
	}
	require.NoError(t, json.Unmarshal(detail, &response), string(detail))
	require.Contains(t, response.Message, fmt.Sprintf("coverage incomplete: missing %q", targetPath))
	if covered == "only-angle-a" {
		require.NotContains(t, response.Message, `angle a: coverage incomplete`)
		require.Contains(t, response.Message, `angle b: coverage incomplete`)
	}
}

func TestE42F03_SuccessorOnlyFailedReceiptWithheldAndQAReplayRejectsOlderOmission(t *testing.T) {
	t.Parallel()
	assertTC005FailedReceiptWithheldOnOmission(t)
	assertTC005QAReplayRejectsPreFixOmission(t)
}

func assertTC005FailedReceiptWithheldOnOmission(t *testing.T) {
	t.Helper()
	x := tc004NewLifecycle(t)
	tc005SuccessorOnlyShapes()[1].setupPred(t, x)
	seed, credit := x.run(t, "first", "fail", nil)
	x.develop(t, "fail-dev")
	tc005SuccessorOnlyShapes()[1].setupSucc(t, x)
	require.NoError(t, os.WriteFile(filepath.Join(x.f.project, "candidate.go"), []byte("package p\n// successor fail\n"), 0600))
	installTC005NativeWriterProvider(t, x, "none", "temp.go")

	unitsFile := filepath.Join(t.TempDir(), "units.json")
	require.NoError(t, os.WriteFile(unitsFile, x.unitManifest(t, seed, credit, "other.go"), 0600))
	result := filepath.Join(t.TempDir(), "fail-incomplete.json")
	cmd := exec.Command(x.f.binary, "run", "B001", "--harness", "codex", "--candidate-paths-file", x.paths, "--review-units-file", unitsFile, "--db", x.f.dbPath, "--json")
	cmd.Dir = x.f.project
	cmd.Env = append(os.Environ(), "PATH="+x.tools+string(os.PathListSeparator)+os.Getenv("PATH"), "DEEP_REVIEW_SKILL_DIR="+x.skill, "TC004_SOURCE="+x.f.project, "TC004_RESULT="+result, "TC004_OUTCOME=fail", "TC004_DRIFT=no", "TC005_OMIT_TARGET=yes")
	_, _ = cmd.CombinedOutput()
	secondDir, second := tc004FindCapture(t, x.f.project, x.runs...)
	t.Cleanup(func() { tc004RemoveSnapshot(x.f.project, second.CandidateRoot) })
	x.f.shark("claim", "B001", "--session", second.SessionID, "--by", "test")
	forged := tc005ForgeMissingSuccessorOnlyEnvelope(t, x.f, second, "none", "temp.go", "fail")
	apply := exec.Command(x.f.binary, "run", "B001", "--apply-result", forged, "--run-id", second.RunID, "--session", second.SessionID, "--workdir", second.CandidateRoot, "--db", x.f.dbPath, "--json")
	apply.Dir = x.f.project
	applyOut, applyErr := apply.CombinedOutput()
	require.NoError(t, applyErr, string(applyOut))
	require.Contains(t, string(x.f.shark("get", "B001")), `"development"`)
	_, hasReceipt, err := gaterun.ReadReviewCoverage(secondDir)
	require.NoError(t, err)
	require.False(t, hasReceipt, "incomplete failed review must not earn a ReviewCoverage receipt")
}

func assertTC005QAReplayRejectsPreFixOmission(t *testing.T) {
	t.Helper()
	f := prepareTC001CompleteReview(t)
	require.NoError(t, os.WriteFile(filepath.Join(f.project, "other.go"), []byte("package p\n"), 0600))
	require.NoError(t, os.WriteFile(filepath.Join(f.project, "temp.go"), []byte("package p\n// pred\n"), 0600))
	commitCC044Files(t, f.project, "other.go", "temp.go")
	priorCommit := tc009Git(t, f.project, nil, "rev-parse", "HEAD")
	priorTree := tc009Git(t, f.project, nil, "rev-parse", "HEAD^{tree}")
	writeTC001ReviewResult(t, f, "pass")
	tc003PreservePredecessor(t, f)
	f.shark("run", "B001", "--apply-result", f.resultPath, "--run-id", "pred-qa-seed", "--session", "fixture-session")
	predDir, err := gaterun.RunDir(f.project, "pred-qa-seed")
	require.NoError(t, err)
	predState, exists, err := gaterun.LoadOperationState(predDir)
	require.NoError(t, err)
	require.True(t, exists)
	tc003ConfigureSuccessfulQAReturn(t, f)
	tc007CommitRemoval(t, f.project, "rm", "temp.go")
	require.NoError(t, os.WriteFile(filepath.Join(f.project, "candidate.go"), []byte("package p\n// restored\n"), 0600))
	commitCC044Files(t, f.project, "candidate.go")
	tc003WriteSuccessor(t, f, priorCommit, priorTree, "pred-qa-seed", predState.OperationDigest, 2)
	tc005PatchSuccessorDeltaOnly(t, f, priorCommit, priorTree, []string{"candidate.go", "temp.go"})
	tc005SeedPreFixAcceptedCodeReview(t, f, "pre-fix-accepted", priorCommit, priorTree, "pred-qa-seed", predState.OperationDigest)

	qaEnvelope := tc005BuildQAPassEnvelope(t, f)
	qaCmd := exec.Command(f.binary, "run", "B001", "--apply-result", qaEnvelope, "--run-id", "qa-reject-old", "--session", "fixture-session", "--db", f.dbPath, "--json")
	qaCmd.Dir = f.project
	qaOut, qaErr := qaCmd.CombinedOutput()
	require.Error(t, qaErr, string(qaOut))
	var qaResp struct {
		Message string `json:"message"`
	}
	require.NoError(t, json.Unmarshal(qaOut, &qaResp), string(qaOut))
	require.Contains(t, qaResp.Message, `coverage incomplete: missing "temp.go"`)
}

func installTC005NativeWriterProvider(t *testing.T, x *tc004Lifecycle, covered, target string) {
	t.Helper()
	_, writer, ok := strings.Cut(tc004HostRunner, "\noutcome=os.environ")
	require.True(t, ok)
	writer = "\noutcome=os.environ" + writer
	writer = strings.Replace(writer, "'dispatched-six-angle'", "'canonical-six-angle'", 1)
	writer = strings.Replace(writer, "'--fallback-reason','native Workflow unavailable',", "", 1)
	writer = strings.Replace(writer, "if '--carry-plan' in runner2: command+=", "command+=", 1)
	additions := ""
	switch covered {
	case "only-angle-a":
		additions = fmt.Sprintf("for n in 'bcdef': angles[n]['reviewed_files']=[p for p in angles[n]['reviewed_files'] if p!=%q]\n", target)
	case "none":
		additions = fmt.Sprintf("for n in 'abcdef': angles[n]['reviewed_files']=[p for p in angles[n]['reviewed_files'] if p!=%q]\n", target)
	}
	invoke := tc006InvokeNativeWorkflow
	if covered != "all" {
		invoke = strings.Replace(invoke, "assert validated['runner_mode']=='canonical-six-angle', validated", "assert validated['runner_mode']=='incomplete', validated", 1)
		invoke = strings.Replace(invoke, "angles,decisions=validated['angle_results'],validated['decisions']", "angles=validated['angle_results']", 1)
		writer = strings.Replace(writer, "assert written.returncode==0, written.stdout+written.stderr", "assert written.returncode==2, written.stdout+written.stderr\nassert 'INCOMPLETE' in written.stdout, written.stdout\nsys.exit(1)", 1)
	}
	hook := "import sys\n" + invoke + `
skill=pathlib.Path(os.environ['DEEP_REVIEW_SKILL_DIR'])
roots=['--project-root',str(root),'--source-root',os.environ['TC004_SOURCE']]
verified=json.loads(subprocess.run(['python3',str(skill/'scripts'/'adaptive_review.py'),'validate-scope','--scope-file',os.environ['REVIEW_PARENT_CAPTURE_SCOPE'],'--preview-file',os.environ['REVIEW_PARENT_PREVIEW_PATH']]+roots,text=True,capture_output=True,check=True).stdout)
` + writer
	provider := strings.Replace(tc004Provider, "encode=lambda value", additions+"\n"+hook+"\nencode=lambda value", 1)
	require.NoError(t, os.WriteFile(filepath.Join(x.tools, "codex"), []byte(provider), 0700))
	require.NoError(t, os.WriteFile(filepath.Join(x.tools, "native-review.js"), []byte(tc006NativeWorkflow), 0600))
	require.NoError(t, os.WriteFile(filepath.Join(x.tools, "angle-reviewer.js"), []byte(tc006AngleReviewer), 0600))
}

func tc005ForgeMissingSuccessorOnlyEnvelope(t *testing.T, f *bugPlanApprovalFixture, receipt *gaterun.CaptureReceipt, covered, target, outKey string) string {
	t.Helper()
	scopeBytes, err := os.ReadFile(filepath.Join(receipt.SourceRoot, ".shark", "runs", receipt.RunID, "capture-scope.json"))
	require.NoError(t, err)
	var scope map[string]any
	require.NoError(t, json.Unmarshal(scopeBytes, &scope))
	rawPreview := f.shark("run", "B001", "--review-preview", receipt.RunID)
	var preview struct {
		CarryUnits map[string][]any `json:"carry_units"`
	}
	require.NoError(t, json.Unmarshal(rawPreview, &preview))
	angles := tc005BuildForgedAngles(scope, preview.CarryUnits, covered, target)
	decisions := map[string]any{"review_contract_version": 3, "candidate_identity": tc005ScopeIdentity(scope), "reviewed_files": scope["changed_files"], "findings": []any{}}
	return tc005WriteForgedResult(t, receipt, scope, scopeBytes, angles, decisions, outKey)
}

func tc005ScopeIdentity(scope map[string]any) map[string]any {
	return map[string]any{"commit": scope["candidate_commit"], "tree": scope["candidate_tree"], "diff_sha256": scope["diff_sha256"], "repair_plan_sha256": scope["repair_plan_sha256"]}
}

func tc005BuildForgedAngles(scope map[string]any, carryUnits map[string][]any, covered, target string) map[string]any {
	identity := tc005ScopeIdentity(scope)
	angles := map[string]any{}
	for _, label := range []string{"a", "b", "c", "d", "e", "f"} {
		units := carryUnits[label]
		fresh := []string{}
		for _, p := range scope["changed_files"].([]any) {
			path := p.(string)
			carried := false
			for _, u := range units {
				if u.(map[string]any)["path"] == path {
					carried = true
				}
			}
			if !carried {
				fresh = append(fresh, path)
			}
		}
		if covered == "only-angle-a" && label == "a" {
			fresh = append(fresh, target)
		}
		angles[label] = map[string]any{"review_contract_version": 3, "candidate_identity": identity, "reviewed_files": fresh, "carried_units": units, "cross_file_fresh": true, "findings": []any{}}
	}
	return angles
}

func tc005WriteForgedResult(t *testing.T, receipt *gaterun.CaptureReceipt, scope map[string]any, scopeBytes []byte, angles, decisions map[string]any, outKey string) string {
	t.Helper()
	angleData, _ := json.Marshal(angles)
	decisionData, _ := json.Marshal(decisions)
	hash := func(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }
	verdict := strings.ToUpper(outKey)
	report := fmt.Sprintf("# Review\n**Runner metadata:** `runner_mode=canonical-six-angle` `specialists_completed=6` `consolidator_completed=True`\n**Base commit:** `%s`\n**Candidate:** `%s` · **Tree:** `%s` · **Diff SHA-256:** `%s`\n**Repair plan SHA-256:** `%s`\n**Retained scope SHA-256:** `%s`\n**Review decisions SHA-256:** `%s` · **Angle results SHA-256:** `%s`\n**Verdict:** %s\n---\nScope: all candidate files and related callers were carefully inspected in this review round. Findings: no defects were found in the manifest. VERDICT: %s\n", scope["base_commit"], scope["candidate_commit"], scope["candidate_tree"], scope["diff_sha256"], scope["repair_plan_sha256"], hash(scopeBytes), hash(decisionData), hash(angleData), verdict, verdict)
	writeRef := func(kind, name string, data []byte) map[string]any {
		require.NoError(t, os.WriteFile(filepath.Join(receipt.CandidateRoot, ".shark", "forged-"+name), data, 0600))
		return map[string]any{"kind": kind, "pointer": ".shark/forged-" + name, "summary": "sha256:" + hash(data)}
	}
	refs := []any{
		map[string]any{"kind": "bug_repair_plan", "pointer": "docs/plan/bugs/B001.repair-plan.md", "summary": "sha256:" + scope["repair_plan_sha256"].(string)},
		map[string]any{"kind": "bug_review_baseline", "pointer": scope["base_commit"]},
		writeRef("bug_review_scope", "scope.json", scopeBytes),
		writeRef("bug_review_report", "report.md", []byte(report)),
		writeRef("bug_review_angles", "angles.json", angleData),
		writeRef("bug_review_decisions", "decisions.json", decisionData),
	}
	env, err := json.Marshal(map[string]any{"kind": "final", "recommended_outcome": outKey, "evidence": refs, "gate_result": map[string]any{"schema_version": 1, "summary": "forged"}})
	require.NoError(t, err)
	outPath := filepath.Join(t.TempDir(), "forged.json")
	require.NoError(t, os.WriteFile(outPath, env, 0600))
	return outPath
}

func tc005PatchSuccessorDeltaOnly(t *testing.T, f *bugPlanApprovalFixture, prior, tree string, deltaPaths []string) {
	t.Helper()
	data, err := os.ReadFile(f.resultPath)
	require.NoError(t, err)
	var env map[string]any
	require.NoError(t, json.Unmarshal(data, &env))
	refs := env["evidence"].([]any)
	scopeRef, reportRef := tc003Ref(t, refs, "bug_review_scope"), tc003Ref(t, refs, "bug_review_report")
	scopePath, reportPath := filepath.Join(f.project, scopeRef["pointer"].(string)), filepath.Join(f.project, reportRef["pointer"].(string))
	scope := tc003ReadJSON(t, scopePath)
	diff := tc001GitBytes(t, f.project, "diff", "--no-ext-diff", "--binary", prior, scope["candidate_commit"].(string))
	scope["successor_delta"] = map[string]any{"predecessor_commit": prior, "predecessor_tree": tree, "changed_files": deltaPaths, "diff_sha256": fmt.Sprintf("%x", sha256.Sum256(diff))}
	scopeBytes, _ := json.Marshal(scope)
	scopeHash := tc003WriteArtifact(t, scopePath, scopeBytes, scopeRef)
	report, err := os.ReadFile(reportPath)
	require.NoError(t, err)
	lines := strings.Split(string(report), "\n")
	for i, line := range lines {
		if strings.HasPrefix(line, "**Retained scope SHA-256:**") {
			lines[i] = fmt.Sprintf("**Retained scope SHA-256:** `%s`", scopeHash)
		}
	}
	tc003WriteArtifact(t, reportPath, []byte(strings.Join(lines, "\n")), reportRef)
	updated, err := json.Marshal(env)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(f.resultPath, updated, 0600))
}

func tc005SeedPreFixAcceptedCodeReview(t *testing.T, f *bugPlanApprovalFixture, runID, prior, tree, predRun, predDigest string) {
	t.Helper()
	resBytes, err := os.ReadFile(f.resultPath)
	require.NoError(t, err)
	dir, err := gaterun.RunDir(f.project, runID)
	require.NoError(t, err)
	_, err = gaterun.CreateResult(dir, resBytes)
	require.NoError(t, err)
	digestBytes, err := gaterun.ComputeBoundOperationDigest("B001", "bug", "code_review", "code_review", resBytes, "", "", "")
	require.NoError(t, err)
	_, err = gaterun.CreateIdentity(dir, gaterun.RunIdentity{RunID: runID, EntityKey: "B001", EntityType: "bug", SourceStatus: "code_review", Gate: "code_review", OperationDigest: digestBytes})
	require.NoError(t, err)
	state := gaterun.NewOperationState(runID, "B001", "bug", "code_review", "code_review", digestBytes)
	state.AdmissionVersion = 1
	require.NoError(t, state.MarkPersistenceComplete())
	require.NoError(t, state.MarkTransitionApplied())
	require.NoError(t, state.Save(dir))
	tc003SeedSuccessorCapture(t, f, runID, prior, tree, predRun, predDigest)
	database, err := db.InitDB(f.dbPath)
	require.NoError(t, err)
	defer func() { require.NoError(t, database.Close()) }()
	metaJSON := fmt.Sprintf(`{"gate":"code_review","outcome_key":"pass","role":"success","run_id":%q,"operation_digest":%q}`, runID, digestBytes)
	reason := fmt.Sprintf("gate code_review outcome pass run %s operation %s", runID, digestBytes)
	_, err = database.ExecContext(context.Background(), `INSERT INTO entity_notes (entity_type, entity_id, note_type, content, metadata)
		SELECT 'bug', id, 'review', ?, ? FROM bugs WHERE key = 'B001'`, reason, metaJSON)
	require.NoError(t, err)
	_, err = database.ExecContext(context.Background(), `INSERT INTO entity_history (entity_type, entity_id, from_status, to_status, changed_by, notes, forced)
		SELECT 'bug', id, 'code_review', 'qa', 'test', ?, 0 FROM bugs WHERE key = 'B001'`, reason)
	require.NoError(t, err)
	_, err = database.ExecContext(context.Background(), `UPDATE bugs SET status = 'qa' WHERE key = 'B001'`)
	require.NoError(t, err)
	var env map[string]any
	require.NoError(t, json.Unmarshal(resBytes, &env))
	refs := env["evidence"].([]any)
	digest := func(kind string) string {
		return strings.TrimPrefix(tc003Ref(t, refs, kind)["summary"].(string), "sha256:")
	}
	scopeData, err := os.ReadFile(filepath.Join(f.project, tc003Ref(t, refs, "bug_review_scope")["pointer"].(string)))
	require.NoError(t, err)
	var scope struct {
		BaseCommit      string `json:"base_commit"`
		CandidateCommit string `json:"candidate_commit"`
		CandidateTree   string `json:"candidate_tree"`
		DiffSHA256      string `json:"diff_sha256"`
		Plan            string `json:"repair_plan_sha256"`
	}
	require.NoError(t, json.Unmarshal(scopeData, &scope))
	h := strings.Repeat("a", 64)
	_, err = gaterun.CreateReviewCoverage(dir, gaterun.ReviewCoverage{Version: 1, EntityKey: "B001", EntityType: "bug", Gate: "code_review", Outcome: "pass", SourceStatus: "code_review", RunID: runID, OperationDigest: digestBytes, Baseline: scope.BaseCommit, PlanDigest: scope.Plan, CandidateCommit: scope.CandidateCommit, CandidateTree: scope.CandidateTree, DiffDigest: scope.DiffSHA256, ScopeDigest: fmt.Sprintf("%x", sha256.Sum256(scopeData)), CaptureDigest: h, AnglesDigest: digest("bug_review_angles"), DecisionsDigest: digest("bug_review_decisions")})
	require.NoError(t, err)
}

func tc005BuildQAPassEnvelope(t *testing.T, f *bugPlanApprovalFixture) string {
	t.Helper()
	resBytes, err := os.ReadFile(f.resultPath)
	require.NoError(t, err)
	var env map[string]any
	require.NoError(t, json.Unmarshal(resBytes, &env))
	refs := env["evidence"].([]any)
	qaRefs := []any{tc003Ref(t, refs, "bug_repair_plan"), tc003Ref(t, refs, "bug_review_baseline"), tc003Ref(t, refs, "bug_review_scope")}
	out, err := json.Marshal(map[string]any{"kind": "final", "recommended_outcome": "pass", "evidence": qaRefs, "gate_result": map[string]any{"schema_version": 1, "summary": "qa pass"}})
	require.NoError(t, err)
	p := filepath.Join(t.TempDir(), "qa-pass.json")
	require.NoError(t, os.WriteFile(p, out, 0600))
	return p
}
