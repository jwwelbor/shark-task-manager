package runner

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

func validateBugReviewAngles(data []byte, scope bugCandidateScope, decisions *bugReviewDecisionIndex, verdict string) error {
	return validateBugReviewAnglesWith(data, scope, decisions, verdict, nil)
}

func validateBugReviewAnglesWith(data []byte, scope bugCandidateScope, decisions *bugReviewDecisionIndex, verdict string, verify bugUnitVerifier) error {
	var angles map[string]bugAngle
	if err := decodeReviewAngles(data, &angles); err != nil || len(angles) != 6 {
		return fmt.Errorf("six angle results are required")
	}
	version := angles["a"].ReviewContractVersion
	if !supportedBugReviewVersion(version) {
		return fmt.Errorf("unsupported angle review contract version")
	}
	if version != decisions.version {
		return fmt.Errorf("angle and decision review contract versions differ")
	}
	matches := newBugAngleMatcher(angles, decisions)
	var issues []error
	for _, name := range []string{"a", "b", "c", "d", "e", "f"} {
		angle, found := angles[name]
		if !found {
			return fmt.Errorf("angle %s missing", name)
		}
		if angle.ReviewContractVersion != version {
			return fmt.Errorf("angle review contract versions differ")
		}
		if err := validateBugReviewAngle(name, angle, scope, matches, verdict, verify); err != nil {
			issues = appendAngleIssues(issues, name, err)
		}
	}
	if len(issues) != 0 {
		return orderedReviewIssues(issues, scope.ChangedFiles)
	}
	return matches.checkRemaining()
}

func decodeReviewAngles(data []byte, angles *map[string]bugAngle) error {
	if err := rejectReviewDuplicateMembers(data); err != nil {
		return err
	}
	return json.Unmarshal(data, angles)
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

func validateBugReviewAngle(name string, angle bugAngle, scope bugCandidateScope, matches *bugAngleMatcher, verdict string, verify bugUnitVerifier) error {
	if !angle.CandidateIdentity.matches(scope) {
		return fmt.Errorf("candidate mismatch")
	}
	if err := checkBugAngleCoverage(name, angle, scope, verify); err != nil {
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
