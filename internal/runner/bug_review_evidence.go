package runner

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
)

var bugReviewVerdict = regexp.MustCompile(`(?i)\bVERDICT\s*:?\s*\*{0,2}\s*:?\s*(PASS(?:-WITH-TRIAGE)?|FAIL)\b`)
var bugContradictoryBlocker = regexp.MustCompile(`\bnot\s+refuted\b|\bblockers?\s+remain\b|\bunresolved\s+blockers?\b`)
var bugIncompleteReport = regexp.MustCompile(`(?i)\bINCOMPLETE\b`)
var bugReviewScopeWord = regexp.MustCompile(`(?i)\b(scope|coverage)\b`)
var bugReviewFindingsWord = regexp.MustCompile(`(?i)\b(findings|defects)\b`)
var bugReviewHeaderField = regexp.MustCompile(`\*\*([^*\n]+):\*\*`)
var bugCLIModel = regexp.MustCompile("\\*\\*Adversarial model:\\*\\*[ \\t]*`([^`\\r\\n]*)`")
var bugCLIFallback = regexp.MustCompile(`\*\*Fallback reason:\*\*[ \t]*([^·\r\n]*)`)

type bugAngleFinding struct {
	RelatedFiles json.RawMessage `json:"related_files,omitempty"`
	Severity     string          `json:"severity"`
	File         reviewGitPath   `json:"file"`
	Line         int             `json:"line"`
	Rule         string          `json:"rule"`
	Summary      string          `json:"summary"`
	Diagnosis    string          `json:"diagnosis"`
	Impact       string          `json:"impact"`
	Evidence     string          `json:"evidence"`
}
type bugReviewIdentity struct {
	Commit string `json:"commit"`
	Tree   string `json:"tree"`
	Diff   string `json:"diff_sha256"`
	Plan   string `json:"repair_plan_sha256"`
}
type bugAngle struct {
	ReviewContractVersion int                 `json:"review_contract_version"`
	CandidateIdentity     bugReviewIdentity   `json:"candidate_identity"`
	ReviewedFiles         reviewGitPaths      `json:"reviewed_files"`
	Findings              []bugAngleFinding   `json:"findings"`
	CarriedUnits          []bugCarriedUnit    `json:"carried_units,omitempty"`
	CrossFileFresh        bool                `json:"cross_file_fresh,omitempty"`
	SiteInspections       []bugSiteInspection `json:"site_inspections,omitempty"`
}

func (id bugReviewIdentity) matches(scope bugCandidateScope) bool {
	return id.Commit == scope.CandidateCommit && id.Tree == scope.CandidateTree && id.Diff == scope.DiffSHA256 && id.Plan == scope.RepairPlanSHA256
}

// verifyBugReviewEvidence validates retained review artifacts without judging their substantive quality.
func verifyBugReviewEvidence(ctx context.Context, req gatepersist.Request, credit *bugCredit) error {
	credit = credit.beginEvaluation()
	_, scopeData, err := readBugEvidence(req, "bug_review_scope")
	if err != nil {
		return err
	}
	var scope bugCandidateScope
	if err := decodeReviewJSON(scopeData, &scope); err != nil {
		return err
	}
	scope.EntityKey = req.EntityKey
	_, data, err := readBugEvidence(req, "bug_review_report")
	if err != nil {
		return err
	}
	header, body, ok := strings.Cut(string(data), "\n---\n")
	if !ok {
		return fmt.Errorf("review report header is missing")
	}
	if err := validateBugReviewHeader(header, scope); err != nil {
		return err
	}
	if err := verifyReviewArtifactHash(header, "Retained scope", scopeData); err != nil {
		return err
	}
	if err := validateBugReviewBody(header, body); err != nil {
		return err
	}
	if err := validateBugReviewArtifacts(ctx, req, scope, header, body, credit); err != nil {
		return err
	}
	return credit.requireExpectedComparison(ctx, req, scope)
}

func validateBugReviewArtifacts(ctx context.Context, req gatepersist.Request, scope bugCandidateScope, header, body string, credit *bugCredit) error {
	_, decisionData, err := readBugEvidence(req, "bug_review_decisions")
	if err != nil {
		return err
	}
	if err := verifyReviewArtifactHash(header, "Review decisions", decisionData); err != nil {
		return err
	}
	verdict := bugReviewVerdict.FindStringSubmatch(header)[1]
	decisions, err := validateBugReviewDecisions(decisionData, scope, verdict)
	if err != nil {
		return err
	}
	if decisions.version == 0 {
		if err := requireHistoricalReview(req); err != nil {
			return err
		}
	}
	if err := requireBugFindingDecisions(body, decisions.byFinding); err != nil {
		return err
	}
	raw, err := validateReviewRunnerEvidence(ctx, req, scope, header, decisions, decisionData, verdict, credit)
	if err != nil {
		return err
	}
	if err := validateBugReviewMaterialImpacts(ctx, req, scope, header, body); err != nil {
		return err
	}
	return validateBugParentTriageObservationRaw(req, scope, decisions.byFinding, raw)
}

func validateReviewRunnerEvidence(ctx context.Context, req gatepersist.Request, scope bugCandidateScope, header string, decisions *bugReviewDecisionIndex, decisionData []byte, verdict string, credit *bugCredit) (map[bugFindingKey]string, error) {
	six, err := bugReviewRunnerIsSix(header)
	if err != nil {
		return nil, err
	}
	if !six {
		if err := decisions.validateCLIContext(ctx, req, scope); err != nil {
			return nil, err
		}
		return nil, resolveCurrentV3FindingPaths(ctx, req, scope, decisions, nil)
	}
	if err := verifyBugAngleArtifact(ctx, req, scope, header, decisions, decisionData, verdict, credit); err != nil {
		return nil, err
	}
	return rawBugFindingSeverities(req)
}

func verifyBugAngleArtifact(ctx context.Context, req gatepersist.Request, scope bugCandidateScope, header string, decisions *bugReviewDecisionIndex, decisionData []byte, verdict string, credit *bugCredit) error {
	_, data, err := readBugEvidence(req, "bug_review_angles")
	if err != nil {
		return err
	}
	if err := verifyReviewArtifactHash(header, "Angle results", data); err != nil {
		return err
	}
	var angles map[string]bugAngle
	if _, err := decodeReviewAnglesForGaps(data, &angles); err != nil {
		return err
	}
	var units []bugCarriedUnit
	for _, angle := range angles {
		units = append(units, angle.CarriedUnits...)
	}
	if err := validateBugReviewAnglesWithContext(ctx, req, data, scope, decisions, verdict, credit.verifier(ctx, req, scope, units)); err != nil {
		return err
	}
	if err := resolveCurrentV3FindingPaths(ctx, req, scope, decisions, angles); err != nil {
		return err
	}
	return verifyBugDiscoveries(decisionData, angles, scope)
}

func resolveCurrentV3FindingPaths(ctx context.Context, req gatepersist.Request, scope bugCandidateScope, decisions *bugReviewDecisionIndex, angles map[string]bugAngle) error {
	if !hasV3PacketFindings(decisions, angles) {
		return nil
	}
	list := make([]bugReviewDecision, 0, len(decisions.byFinding))
	for _, decision := range decisions.byFinding {
		list = append(list, decision)
	}
	return resolveV3PacketFindingPaths(ctx, req, scope, list, angles)
}

func hasV3PacketFindings(decisions *bugReviewDecisionIndex, angles map[string]bugAngle) bool {
	if decisions != nil && decisions.version == 3 {
		return true
	}
	for _, angle := range angles {
		if angle.ReviewContractVersion == 3 {
			return true
		}
	}
	return false
}

func requireBugFindingDecisions(body string, decisions map[bugFindingKey]bugReviewDecision) error {
	seen := make(map[string]bool)
	for _, line := range strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n") {
		marker := bugFindingDetail.FindStringSubmatch(line)
		if marker == nil {
			continue
		}
		if seen[marker[2]] {
			return fmt.Errorf("report finding IDs must be unique")
		}
		seen[marker[2]] = true
		matches := 0
		for _, decision := range decisions {
			if decision.FindingID == marker[2] {
				matches++
				if decision.Severity != strings.ToLower(marker[3]) || decision.Disposition != strings.ToLower(marker[4]) || decision.Disposition == "refuted" {
					return fmt.Errorf("report finding decision does not match")
				}
			}
		}
		if matches != 1 {
			return fmt.Errorf("report finding requires its matching retained decision")
		}
	}
	return nil
}

func verifyReviewArtifactHash(header, label string, data []byte) error {
	digest := sha256.Sum256(data)
	if !strings.Contains(header, fmt.Sprintf("**%s SHA-256:** `%x`", label, digest)) {
		return fmt.Errorf("%s digest does not match report", label)
	}
	return nil
}
func validateBugReviewHeader(header string, scope bugCandidateScope) error {
	if err := validateUniqueBugReviewHeader(header); err != nil {
		return err
	}
	for label, value := range map[string]string{"Base commit": scope.BaseCommit, "Candidate": scope.CandidateCommit, "Tree": scope.CandidateTree, "Diff SHA-256": scope.DiffSHA256, "Repair plan SHA-256": scope.RepairPlanSHA256} {
		if value == "" || !strings.Contains(header, "**"+label+":** `"+value+"`") {
			return fmt.Errorf("review report %s mismatch", label)
		}
	}
	return nil
}

func validateUniqueBugReviewHeader(header string) error {
	seen := map[string]bool{}
	for _, match := range bugReviewHeaderField.FindAllStringSubmatch(header, -1) {
		name := strings.ToLower(match[1])
		if seen[name] {
			return fmt.Errorf("review report has duplicate %s field", name)
		}
		seen[name] = true
	}
	for _, key := range []string{"runner_mode", "specialists_completed", "consolidator_completed"} {
		if strings.Count(strings.ToLower(header), "`"+key+"=") != 1 {
			return fmt.Errorf("review report has missing or duplicate %s metadata", key)
		}
	}
	if strings.Contains(header, "**Review contract:** `2`") {
		for _, key := range []string{"Requested model", "Verified effective model"} {
			if !seen[strings.ToLower(key)] {
				return fmt.Errorf("impact-based review report is missing %s metadata", key)
			}
		}
	}
	if len(bugReviewVerdict.FindAllStringSubmatch(header, -1)) != 1 {
		return fmt.Errorf("review report must have one header verdict")
	}
	return nil
}

var bugCurrentComplete = regexp.MustCompile(`(?i)^CURRENT_REVIEW_STATUS:[ \t]*COMPLETE[ \t]*$`)
var bugCurrentField = regexp.MustCompile(`(?i)\bCURRENT_REVIEW_STATUS\b`)
var bugHistoricalStatus = regexp.MustCompile(`(?i)^HISTORICAL_REVIEW_STATUS:[ \t]*DID_NOT_FINISH[ \t]*$`)
var bugFindingDetail = regexp.MustCompile(`(?i)^FINDING_DETAIL:[ \t]*INCOMPLETE (VALIDATION|PRODUCT BEHAVIOR)[ \t]*\|[ \t]*(F-[1-9][0-9]*)[ \t]*\|[ \t]*(blocker|non-blocker|nit)[ \t]*\|[ \t]*([a-z0-9_-]+)[ \t]*$`)

var bugExplicitUnfinished = regexp.MustCompile(`(?i)\b(current|this|the[ \t]+current)[ \t]+(review|report|assessment|inspection)[ \t]+((is|was|did|has|remains)[ \t]+)*((still[ \t]+)?unfinished|not[ \t]+(yet[ \t]+)?(finish|finished|complete|completed)|failed[ \t]+to[ \t]+finish|only[ \t]+partially[ \t]+complete|did_not_finish)\b`)

func statusSafeBody(body string) bool {
	if bugExplicitUnfinished.MatchString(body) {
		return false
	}
	var status reviewBodyStatus
	for _, line := range strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n") {
		if !status.accept(line) {
			return false
		}
	}
	return status.current <= 1 && status.history <= 1 && (!status.footer || status.current == 1)
}

type reviewBodyStatus struct {
	current int
	history int
	footer  bool
}

func (status *reviewBodyStatus) accept(line string) bool {
	if bugCurrentField.MatchString(line) {
		status.current++
		if !bugCurrentComplete.MatchString(line) {
			return false
		}
	}
	historical, finding := bugHistoricalStatus.MatchString(line), bugFindingDetail.MatchString(line)
	if historical {
		status.history++
	}
	if historical || finding {
		status.footer = true
	} else if status.footer && strings.TrimSpace(line) != "" {
		return false
	}
	return !bugIncompleteReport.MatchString(line) || finding
}

func validateBugReviewBody(header, body string) error {
	if !utf8.ValidString(body) || !statusSafeBody(body) || utf8.RuneCountInString(strings.TrimSpace(body)) < 80 {
		return fmt.Errorf("review report is incomplete")
	}
	if err := validateReviewBodyVerdicts(header, body); err != nil {
		return err
	}
	return validateBugReviewBodyCoverage(body)
}

func validateReviewBodyVerdicts(header, body string) error {
	verdict := bugReviewVerdict.FindStringSubmatch(header)
	verdicts := bugReviewVerdict.FindAllStringSubmatch(body, -1)
	if len(verdict) == 0 || len(verdicts) == 0 {
		return fmt.Errorf("review verdict is missing")
	}
	if strings.EqualFold(verdict[1], "PASS") {
		for _, line := range strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n") {
			if bugFindingDetail.MatchString(line) {
				return fmt.Errorf("clean review pass contains a finding")
			}
		}
	}
	for _, v := range verdicts {
		if !strings.EqualFold(v[1], verdict[1]) || strings.EqualFold(v[1], "FAIL") {
			return fmt.Errorf("review verdict is not a consistent pass")
		}
	}
	return nil
}
func validateBugReviewBodyCoverage(body string) error {
	lower := strings.ToLower(body)
	checked := strings.ReplaceAll(strings.ReplaceAll(lower, "no blockers remain", ""), "no unresolved blockers", "")
	if bugContradictoryBlocker.MatchString(checked) {
		return fmt.Errorf("review report describes an unresolved blocker")
	}
	if !bugReviewScopeWord.MatchString(body) || !bugReviewFindingsWord.MatchString(body) {
		return fmt.Errorf("review report lacks scope or findings")
	}
	return nil
}
func bugReviewRunnerIsSix(header string) (bool, error) {
	if !strings.Contains(header, "`consolidator_completed=True`") {
		return false, fmt.Errorf("review consolidation is incomplete")
	}
	six := strings.Contains(header, "`runner_mode=canonical-six-angle`") || strings.Contains(header, "`runner_mode=dispatched-six-angle`")
	if six {
		if !strings.Contains(header, "`specialists_completed=6`") {
			return false, fmt.Errorf("six-angle review is incomplete")
		}
		if strings.Contains(header, "`runner_mode=dispatched-six-angle`") && !validBugFallback(header) {
			return false, fmt.Errorf("review runner is incomplete")
		}
		return true, nil
	}
	if !validBugCLIHeader(header) {
		return false, fmt.Errorf("review runner is incomplete")
	}
	return false, nil
}
func validBugCLIHeader(header string) bool {
	if !strings.Contains(header, "`runner_mode=adversarial-cli`") || !strings.Contains(header, "`specialists_completed=0`") {
		return false
	}
	model := bugCLIModel.FindStringSubmatch(header)
	if len(model) != 2 {
		return false
	}
	return meaningfulBugReviewMetadata(model[1]) && validBugFallback(header)
}

func validBugFallback(header string) bool {
	reason := bugCLIFallback.FindStringSubmatch(header)
	return len(reason) == 2 && meaningfulBugReviewMetadata(reason[1])
}

func meaningfulBugReviewMetadata(value string) bool {
	value = strings.ToLower(strings.TrimSpace(strings.Trim(strings.TrimSpace(value), "`")))
	return value != "" && value != "none" && value != "unknown"
}

// requireHistoricalReview admits an unversioned packet only for an operation
// that the parent already applied under the pre-v2 provenance contract. A
// pending journal, a missing journal or a run admitted under the current
// contract grants no such eligibility.
func requireHistoricalReview(req gatepersist.Request) error {
	state, exists, err := gaterun.LoadOperationState(req.RunDir)
	if err != nil || !exists || state.PersistenceState != gaterun.PersistenceStateTransitioned || state.AdmissionVersion != gatepersist.BoundAdmissionVersion {
		return fmt.Errorf("unversioned review packet requires review_contract_version 2: only a review applied before that contract is eligible")
	}
	return nil
}
