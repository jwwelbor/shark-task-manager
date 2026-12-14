package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
)

func validateBugReviewAngles(data []byte, scope bugCandidateScope, decisions *bugReviewDecisionIndex, verdict string) error {
	return validateBugReviewAnglesWith(data, scope, decisions, verdict, nil)
}

var reviewAngleNames = []string{"a", "b", "c", "d", "e", "f"}

func validateBugReviewAnglesWith(data []byte, scope bugCandidateScope, decisions *bugReviewDecisionIndex, verdict string, verify bugUnitVerifier) error {
	return validateBugReviewAnglesWithContext(context.Background(), gatepersist.Request{}, data, scope, decisions, verdict, verify)
}

func validateBugReviewAnglesWithContext(ctx context.Context, req gatepersist.Request, data []byte, scope bugCandidateScope, decisions *bugReviewDecisionIndex, verdict string, verify bugUnitVerifier) error {
	var angles map[string]bugAngle
	listIssues, err := decodeReviewAnglesForGaps(data, &angles)
	if err != nil {
		return fmt.Errorf("six angle results are required: %w", err)
	}
	ob, obErr := resolveSuccessorObligations(ctx, req, scope)
	matches := newBugAngleMatcher(angles, decisions)
	issues := append(listIssues, missingAngleGaps(angles, ob.required)...)
	if len(angles) == 0 && obErr != nil {
		issues = append(issues, obErr)
	}
	for _, name := range reviewAngleNames {
		angle, found := angles[name]
		if !found {
			continue
		}
		if angle.ReviewContractVersion != decisions.version {
			issues = appendAngleIssues(issues, name, fmt.Errorf("angle and decision review contract versions differ"))
		}
		if err := validateBugReviewAngleContext(name, angle, scope, ob, obErr, matches, verdict, verify); err != nil {
			issues = appendAngleIssues(issues, name, err)
		}
	}
	if len(issues) != 0 {
		return orderedReviewIssues(issues, ob.required)
	}
	return matches.checkRemaining()
}

func decodeReviewAngles(data []byte, angles *map[string]bugAngle) error {
	return decodeReviewJSON(data, angles)
}

// decodeReviewAnglesForGaps drops each unreadable file list and reports why, so
// that coverage validation can still name every unmet path. A dropped list
// earns no inspection credit.
func decodeReviewAnglesForGaps(data []byte, angles *map[string]bugAngle) ([]error, error) {
	var raw map[string]json.RawMessage
	if err := decodeReviewJSON(data, &raw); err != nil {
		return nil, err
	}
	var issues []error
	decoded := make(map[string]bugAngle, len(raw))
	for name, packet := range raw {
		angle, angleIssues, err := decodeReviewAngleForGaps(name, packet)
		issues = append(issues, angleIssues...)
		if err != nil {
			// An unreadable packet earns no credit, but must not hide other angles' gaps.
			if isReviewAngle(name) {
				issues = append(issues, fmt.Errorf("angle %s: unreadable packet: %w", name, err))
			}
			continue
		}
		decoded[name] = angle
	}
	*angles = decoded
	return issues, nil
}

func decodeReviewAngleForGaps(name string, packet json.RawMessage) (bugAngle, []error, error) {
	var angle bugAngle
	var fields map[string]json.RawMessage
	if err := decodeReviewJSON(packet, &fields); err != nil {
		return angle, nil, err
	}
	var issues []error
	if isReviewAngle(name) {
		issues = dropUnreadableReviewedFiles(name, fields)
	}
	data, err := json.Marshal(fields)
	if err != nil {
		return angle, issues, err
	}
	return angle, issues, decodeReviewJSON(data, &angle)
}

func dropUnreadableReviewedFiles(name string, angle map[string]json.RawMessage) []error {
	var issues []error
	for key, value := range angle {
		if !strings.EqualFold(key, "reviewed_files") {
			continue
		}
		var paths reviewGitPaths
		err := decodeReviewJSON(value, &paths)
		if err == nil {
			continue
		}
		delete(angle, key)
		if string(value) != "null" {
			issues = append(issues, fmt.Errorf("angle %s: unreadable reviewed_files: %w", name, err))
		}
	}
	return issues
}

func missingAngleGaps(angles map[string]bugAngle, manifest []string) []error {
	var gaps []error
	for _, name := range reviewAngleNames {
		if _, found := angles[name]; found {
			continue
		}
		for _, path := range manifest {
			gaps = append(gaps, reviewGap(path, fmt.Errorf("angle %s: coverage incomplete: missing %s", name, quoteReviewGitPath(path))))
		}
	}
	if len(angles) != len(reviewAngleNames) || len(gaps) != 0 {
		gaps = append(gaps, fmt.Errorf("six angle results are required"))
	}
	return gaps
}

func (k bugFindingKey) site() bugFindingKey {
	k.Origin, k.Evidence = "", ""
	return k
}

func (f bugAngleFinding) site() bugFindingKey {
	return bugFindingKey{File: f.File, Line: f.Line, Rule: f.Rule, Summary: f.Summary, Diagnosis: f.Diagnosis}
}

type bugAngleMatcher struct {
	decisions  *bugReviewDecisionIndex
	siteCounts map[bugFindingKey]int
	matched    map[bugFindingKey]bool
}

func newBugAngleMatcher(angles map[string]bugAngle, decisions *bugReviewDecisionIndex) *bugAngleMatcher {
	counts := make(map[bugFindingKey]int)
	for _, angle := range angles {
		for _, finding := range angle.Findings {
			counts[finding.site()]++
		}
	}
	return &bugAngleMatcher{decisions: decisions, siteCounts: counts, matched: make(map[bugFindingKey]bool)}
}

func (m *bugAngleMatcher) match(origin string, f bugAngleFinding) (bugReviewDecision, bool) {
	site := f.site()
	key := site
	if m.decisions.version == 0 {
		decision, ok := m.decisions.byFinding[key]
		return decision, ok
	}
	key.Origin, key.Evidence = origin, f.Evidence
	decision, ok := m.decisions.byFinding[key]
	if !ok && m.siteCounts[site] == 1 {
		key = site
		decision, ok = m.decisions.byFinding[key]
	}
	if !ok || m.matched[key] || decision.Evidence != f.Evidence || (m.decisions.version == 3 && !equalFindingRelatedPaths(decision.RelatedFiles, f.RelatedFiles)) {
		return bugReviewDecision{}, false
	}
	m.matched[key] = true
	return decision, true
}

func (m *bugAngleMatcher) checkRemaining() error {
	if m.decisions.version == 0 {
		return nil
	}
	for key, decision := range m.decisions.byFinding {
		if key.Origin == "" && !m.matched[key] && m.siteCounts[key] > 0 {
			return fmt.Errorf("ambiguous extra decision %s at %s:%d", decision.FindingID, quoteReviewGitPath(string(key.File)), key.Line)
		}
		if key.Origin == "single-reviewer" || (isReviewAngle(key.Origin) && !m.matched[key]) {
			return fmt.Errorf("angle %s has no raw observation for %s at %s:%d", key.Origin, decision.FindingID, quoteReviewGitPath(string(key.File)), key.Line)
		}
	}
	return nil
}

func validateBugReviewAngleContext(name string, angle bugAngle, scope bugCandidateScope, ob successorObligations, obErr error, matches *bugAngleMatcher, verdict string, verify bugUnitVerifier) error {
	var identity error
	if !angle.CandidateIdentity.matches(scope) {
		identity = fmt.Errorf("candidate mismatch")
	}
	if err := errors.Join(identity, checkBugAngleCoverageWithObligations(name, angle, scope, ob, obErr, verify)); err != nil {
		return err
	}
	if angle.Findings == nil {
		return fmt.Errorf("findings missing")
	}
	for _, finding := range angle.Findings {
		if angle.ReviewContractVersion == 3 {
			if _, err := findingRelatedPaths(finding.RelatedFiles); err != nil {
				return err
			}
		}
		if err := validateFindingSupport(angle.ReviewContractVersion, finding.Severity, finding.Impact, finding.Evidence); err != nil {
			return err
		}
		if err := validateBugAngleFinding(name, finding, matches, verdict); err != nil {
			return err
		}
	}
	return nil
}
func verifyDeclaredReviewPaths(inspected, required []string) error {
	var gaps []error
	if inspected == nil {
		gaps = append(gaps, fmt.Errorf("reviewed_files missing"))
	}
	seen := make(map[string]bool, len(inspected))
	for _, path := range inspected {
		if !validReviewGitPath(path) {
			return fmt.Errorf("invalid reviewed_files path %s", quoteReviewGitPath(path))
		}
		seen[path] = true
	}
	for _, path := range required {
		if !seen[path] {
			gaps = append(gaps, reviewGap(path, fmt.Errorf("coverage incomplete: missing %s", quoteReviewGitPath(path))))
		}
	}
	return errors.Join(gaps...)
}

func validateBugAngleFinding(name string, f bugAngleFinding, matches *bugAngleMatcher, verdict string) error {
	if !validBugAngleFinding(f) {
		return fmt.Errorf("finding malformed")
	}
	decision, found := matches.match(name, f)
	if !found {
		if f.Severity == "blocker" {
			return fmt.Errorf("unresolved blocker")
		}
		return fmt.Errorf("finding has no explicit disposition at %s:%d", quoteReviewGitPath(string(f.File)), f.Line)
	}
	if f.Severity == "blocker" && !strings.EqualFold(verdict, "FAIL") && !resolvedBugRawBlocker(decision, verdict) {
		return fmt.Errorf("unresolved blocker")
	}
	return nil
}

func resolvedBugRawBlocker(decision bugReviewDecision, verdict string) bool {
	if decision.Severity == "blocker" {
		return decision.Disposition == "refuted"
	}
	return strings.EqualFold(verdict, "PASS-WITH-TRIAGE") && decision.Disposition != "refuted"
}
func validBugAngleFinding(f bugAngleFinding) bool {
	if f.Severity != "blocker" && f.Severity != "non-blocker" && f.Severity != "nit" {
		return false
	}
	return f.File != "" && f.Line > 0 && f.Rule != "" && f.Summary != "" && f.Diagnosis != ""
}
