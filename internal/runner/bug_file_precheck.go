package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/jwwelbor/shark-task-manager/internal/filelength"
	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/workercontrol"
)

const bugFileLengthCheckName = "go-file-length-500"

const maxBugFileCheckOutput = 4096

type bugFileCheckResult struct {
	RunID         string
	Baseline      string
	CandidateTree string
	ChangedFiles  string
	Output        string
	Passed        bool
}

type boundedCommandOutput struct {
	data      bytes.Buffer
	truncated bool
}

func (w *boundedCommandOutput) Write(p []byte) (int, error) {
	remaining := maxBugFileCheckOutput - w.data.Len()
	if remaining <= 0 {
		w.truncated = w.truncated || len(p) > 0
		return len(p), nil
	}
	if len(p) > remaining {
		_, _ = w.data.Write(p[:remaining])
		w.truncated = true
		return len(p), nil
	}
	_, _ = w.data.Write(p)
	return len(p), nil
}

func runBugFileLengthCheck(ctx context.Context, workDir, baseline string) (bugFileCheckResult, error) {
	result := bugFileCheckResult{Baseline: "unavailable", CandidateTree: "unavailable", ChangedFiles: "unknown"}
	if strings.TrimSpace(workDir) == "" || strings.TrimSpace(baseline) == "" {
		return result, fmt.Errorf("bug file-length precheck requires a work directory and accepted baseline")
	}
	checked, err := filelength.CheckWorktree(ctx, workDir, baseline)
	return formatBugFileCheck(result, checked, err)
}

func formatBugFileCheck(result bugFileCheckResult, checked filelength.Result, err error) (bugFileCheckResult, error) {
	populateBugFileIdentity(&result, checked)
	reason, violation := bugFileCheckReason(err)
	result.Passed = reason == "passed" && result.CandidateTree != "" && result.CandidateTree != "unavailable" && result.ChangedFiles != "unknown"
	if err == nil && !result.Passed {
		err = errors.New("trusted file-length checker returned incomplete candidate identity")
		reason = "local_check_unavailable"
	}
	result.Output = formatBugFileOutput(result, checked, reason, violation)
	return result, err
}

func populateBugFileIdentity(result *bugFileCheckResult, checked filelength.Result) {
	result.Baseline = "unavailable"
	result.ChangedFiles = "unknown"
	if checked.Baseline != "" {
		result.Baseline = checked.Baseline
	}
	if checked.CandidateTree != "" {
		result.CandidateTree = checked.CandidateTree
	}
	if checked.InventoryComplete {
		result.ChangedFiles = strconv.Itoa(checked.ChangedFiles)
	}
	result.Passed = result.CandidateTree != "" && result.CandidateTree != "unavailable" && result.ChangedFiles != "unknown"
}

func bugFileCheckReason(err error) (string, *filelength.LimitExceededError) {
	if err == nil {
		return "passed", nil
	}
	var violation *filelength.LimitExceededError
	if errors.As(err, &violation) {
		return "file_length_exceeded", violation
	}
	return "local_check_unavailable", nil
}

func formatBugFileOutput(result bugFileCheckResult, checked filelength.Result, reason string, violation *filelength.LimitExceededError) string {
	output := &boundedCommandOutput{}
	if result.Passed {
		fmt.Fprintf(output, "check-file-length passed baseline=%s candidate_tree=%s changed_files=%s\n", result.Baseline, result.CandidateTree, result.ChangedFiles)
	} else {
		fmt.Fprintf(output, "check-file-length failed baseline=%s candidate_tree=%s changed_files=%s\n", result.Baseline, result.CandidateTree, result.ChangedFiles)
	}
	fmt.Fprintf(output, "reason=%s\n", reason)
	if violation != nil {
		pathHex, truncated := filelength.EncodedViolationPath(violation.Path)
		if truncated {
			fmt.Fprintln(output, "violation_path_truncated=true")
		} else {
			fmt.Fprintf(output, "violation_path_hex=%s\n", pathHex)
		}
		fmt.Fprintf(output, "line_counts=baseline:%d,candidate:%d,limit:%d\n", violation.BaselineLines, violation.CandidateLines, violation.Limit)
	}
	filelength.WriteChangedPaths(output, checked.ChangedPaths)
	formatted := strings.TrimSpace(output.data.String())
	if output.truncated {
		formatted = truncateUTF8(formatted, 3584) + " [output truncated]"
	}
	return formatted
}

func truncateUTF8(value string, maxBytes int) string {
	if len(value) <= maxBytes {
		return value
	}
	value = value[:maxBytes]
	for !utf8.ValidString(value) && len(value) > 0 {
		value = value[:len(value)-1]
	}
	return value
}

func isBugDevelopmentReviewHandoff(req GateIngestRequest, role gateresult.OutcomeRole, target string) bool {
	return req.EntityType == models.EntityTypeBug && req.Gate == "development" && role == gateresult.RoleSuccess && target == "code_review"
}

func enforceBugDevelopmentFileCheck(ctx context.Context, req GateIngestRequest, env *workercontrol.Envelope, result *gateresult.GateResult, role gateresult.OutcomeRole, target string) (GateIngestRequest, *workercontrol.Envelope, *gateresult.GateResult, gateresult.OutcomeRole, string, error) {
	if !isBugDevelopmentReviewHandoff(req, role, target) {
		return req, env, result, role, target, nil
	}
	baseline, ok := acceptedBugReviewBaseline(env.Evidence)
	check := bugFileCheckResult{CandidateTree: "unavailable", ChangedFiles: "unknown"}
	var checkErr error
	if !ok {
		checkErr = errors.New("missing or ambiguous bug_review_baseline evidence")
		check.Output = "check-file-length failed baseline=unavailable candidate_tree=unavailable changed_files=unknown\nreason=baseline_mismatch"
	} else {
		workDir := req.WorkingDir
		if workDir == "" {
			workDir = req.ProjectRoot
		}
		check, checkErr = runBugFileLengthCheck(ctx, workDir, baseline)
	}
	if ctx.Err() != nil {
		return req, env, result, role, target, ctx.Err()
	}
	if checkErr != nil && check.Output == "" {
		check.Output = "reason=local_check_unavailable"
	}
	if check.Baseline == "" {
		check.Baseline = "unavailable"
	}
	check.RunID = req.RunID
	if check.Passed {
		return appendBugFileCheckPass(req, env, result, role, target, check)
	}
	return routeBugFileCheckFailure(req, env, check)
}

func appendBugFileCheckPass(req GateIngestRequest, env *workercontrol.Envelope, result *gateresult.GateResult, role gateresult.OutcomeRole, target string, check bugFileCheckResult) (GateIngestRequest, *workercontrol.Envelope, *gateresult.GateResult, gateresult.OutcomeRole, string, error) {
	env.Evidence = append(env.Evidence, makeBugFileCheckEvidence(req.RunID, check))
	encoded, err := json.Marshal(env)
	if err != nil {
		return req, env, result, role, target, fmt.Errorf("encode parent file-check evidence: %w", err)
	}
	req.EnvelopeBytes = encoded
	return req, env, result, role, target, nil
}

func routeBugFileCheckFailure(req GateIngestRequest, env *workercontrol.Envelope, check bugFileCheckResult) (GateIngestRequest, *workercontrol.Envelope, *gateresult.GateResult, gateresult.OutcomeRole, string, error) {
	failRole, configuredFail := req.OutcomeRoles["fail"]
	_, configuredTarget := req.Outcomes["fail"]
	if !configuredFail || !configuredTarget || failRole != gateresult.RoleRouteRework {
		return req, env, nil, "", "", fmt.Errorf("bug development file check failed but the workflow has no configured fail route")
	}
	failedResult := parentFileCheckFailure(req.EntityKey, check)
	failurePayload, err := json.Marshal(failedResult)
	if err != nil {
		return req, env, nil, "", "", fmt.Errorf("encode parent file-check gate result: %w", err)
	}
	env.RecommendedOutcome = "fail"
	env.GateResult = failurePayload
	env.Evidence = retainedFileCheckEvidence(env.Evidence, makeBugFileCheckEvidence(req.RunID, check))
	encoded, err := json.Marshal(env)
	if err != nil {
		return req, env, failedResult, "", "", fmt.Errorf("encode parent file-check failure: %w", err)
	}
	req.EnvelopeBytes = encoded
	role, target, err := resolveGateRoute(req, env, failedResult)
	if err != nil {
		return req, env, failedResult, role, target, fmt.Errorf("route parent file-check failure: %w", err)
	}
	return req, env, failedResult, role, target, nil
}

func acceptedBugReviewBaseline(evidence []workercontrol.EvidenceRef) (string, bool) {
	baseline := ""
	for _, ref := range evidence {
		if ref.Kind != "bug_review_baseline" {
			continue
		}
		if baseline != "" || ref.Pointer == "" {
			return "", false
		}
		baseline = ref.Pointer
	}
	return baseline, baseline != ""
}

func makeBugFileCheckEvidence(runID string, result bugFileCheckResult) workercontrol.EvidenceRef {
	outcome := "fail"
	if result.Passed {
		outcome = "pass"
	}
	summary := fmt.Sprintf("run_id=%s check=%s baseline=%s candidate_tree=%s outcome=%s changed_files=%s output=%s", runID, bugFileLengthCheckName, result.Baseline, result.CandidateTree, outcome, result.ChangedFiles, result.Output)
	return workercontrol.EvidenceRef{Kind: "deterministic_check", Pointer: bugFileLengthCheckName, Summary: truncateFileCheckSummary(summary, workercontrol.SummaryMaxBytes)}
}

// truncateFileCheckSummary preserves complete encoded paths and makes omitted
// diagnostics visible to readers of the persisted, bounded evidence.
func truncateFileCheckSummary(value string, limit int) string {
	const marker = " [output truncated]"
	if len(value) <= limit {
		return value
	}
	prefix := truncateUTF8(value, limit-len(marker))
	lineStart := strings.LastIndex(prefix, "\n") + 1
	line := prefix[lineStart:]
	if line != "" && (strings.HasPrefix("changed_path_hex=", line) || strings.HasPrefix("violation_path_hex=", line)) {
		prefix = prefix[:lineStart]
	}
	for _, key := range []string{"changed_path_hex=", "violation_path_hex="} {
		if start := strings.LastIndex(prefix, key); start >= 0 && !strings.Contains(prefix[start:], "\n") {
			prefix = prefix[:start]
		}
	}
	return prefix + marker
}

func retainedFileCheckEvidence(evidence []workercontrol.EvidenceRef, check workercontrol.EvidenceRef) []workercontrol.EvidenceRef {
	retained := make([]workercontrol.EvidenceRef, 0, 2)
	for _, ref := range evidence {
		if ref.Kind == "bug_review_baseline" || ref.Kind == "bug_repair_plan" {
			retained = append(retained, ref)
		}
	}
	return append(retained, check)
}
