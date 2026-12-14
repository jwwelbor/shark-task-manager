package runner

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/projectdocs"
	"github.com/jwwelbor/shark-task-manager/internal/workercontrol"
)

func bugEvidenceProject(req gatepersist.Request) string {
	if req.EvidenceRoot != "" {
		return req.EvidenceRoot
	}
	return filepath.Dir(filepath.Dir(filepath.Dir(req.RunDir)))
}

// readBugEvidence resolves one digest-bound, project-local regular file.
func readBugEvidence(req gatepersist.Request, kind string) (workercontrol.EvidenceRef, []byte, error) {
	ref, err := findBugEvidence(req, kind)
	if err != nil {
		return ref, nil, err
	}
	expected, err := validateBugEvidenceRef(ref)
	if err != nil {
		return ref, nil, err
	}
	roots, err := bugEvidenceRoots(req, ref)
	if err != nil {
		return ref, nil, err
	}
	var readErr error
	for _, root := range roots {
		data, err := readBoundedBugEvidence(root, ref.Pointer, bugEvidenceLimit(kind))
		if err != nil {
			readErr = err
			continue
		}
		digest := sha256.Sum256(data)
		if strings.EqualFold(hex.EncodeToString(digest[:]), hex.EncodeToString(expected)) {
			return ref, data, nil
		}
		readErr = fmt.Errorf("evidence digest is stale")
	}
	return ref, nil, readErr
}

func bugEvidenceRoots(req gatepersist.Request, ref workercontrol.EvidenceRef) ([]string, error) {
	parent := filepath.Dir(filepath.Dir(filepath.Dir(req.RunDir)))
	switch ref.Kind {
	case "bug_parent_triage_observation":
		want := filepath.ToSlash(filepath.Join(".shark", "runs", filepath.Base(req.RunDir), "parent-triage-observation.json"))
		if ref.Pointer != want {
			return nil, fmt.Errorf("host observation must belong to the original review run at %s", want)
		}
		return []string{parent}, nil
	case "bug_repair_plan", "plan_review_report":
		if req.EvidenceRoot != "" {
			return []string{req.EvidenceRoot, parent}, nil
		}
	}
	return []string{bugEvidenceProject(req)}, nil
}

func findBugEvidence(req gatepersist.Request, kind string) (workercontrol.EvidenceRef, error) {
	envelope, err := workercontrol.Decode(req.EnvelopeJSON)
	if err != nil {
		return workercontrol.EvidenceRef{}, err
	}
	return selectBugEvidence(envelope.Evidence, kind)
}

func selectBugEvidence(refs []workercontrol.EvidenceRef, kind string) (workercontrol.EvidenceRef, error) {
	var found *workercontrol.EvidenceRef
	for i := range refs {
		if refs[i].Kind == kind {
			if found != nil {
				return workercontrol.EvidenceRef{}, fmt.Errorf("exactly one %s reference is required", kind)
			}
			found = &refs[i]
		}
	}
	if found == nil {
		return workercontrol.EvidenceRef{}, fmt.Errorf("%s evidence is required", kind)
	}
	return *found, nil
}
func validateBugEvidenceRef(ref workercontrol.EvidenceRef) ([]byte, error) {
	if !filepath.IsLocal(ref.Pointer) || ref.Pointer == "." {
		return nil, fmt.Errorf("evidence path must be local to project")
	}
	if !strings.HasPrefix(ref.Summary, "sha256:") {
		return nil, fmt.Errorf("evidence digest is required")
	}
	expected, err := hex.DecodeString(strings.TrimPrefix(ref.Summary, "sha256:"))
	if err != nil || len(expected) != sha256.Size {
		return nil, fmt.Errorf("invalid evidence digest")
	}
	return expected, nil
}
func bugEvidenceLimit(kind string) int64 {
	switch kind {
	case "bug_review_scope", "bug_review_report", "bug_review_decisions", "bug_review_angles", "bug_review_material_impacts", "bug_review_material_dispositions", "bug_parent_triage_observation":
		return projectdocs.MaxDocumentBytes
	default:
		return 2 * 1024 * 1024
	}
}

func readBoundedBugEvidence(projectRoot, path string, limit int64) ([]byte, error) {
	return projectdocs.ReadBounded(projectRoot, path, limit)
}

// readBugReviewScope binds a gate result to the exact saved scope and verifies
// that the source still produces the reviewed tree before any transition.
func readBugReviewScope(ctx context.Context, req gatepersist.Request) (workercontrol.EvidenceRef, error) {
	ref, data, err := readBugEvidence(req, "bug_review_scope")
	if err != nil {
		return ref, err
	}
	baseline, err := readBugBaseline(req)
	if err != nil {
		return ref, err
	}
	var scope bugCandidateScope
	if err := decodeReviewJSON(data, &scope); err != nil {
		return ref, err
	}
	if scope.BaseCommit != baseline {
		return ref, fmt.Errorf("review scope baseline differs from approved baseline")
	}
	planRef, err := findBugEvidence(req, "bug_repair_plan")
	if err != nil {
		return ref, err
	}
	if !strings.EqualFold("sha256:"+scope.RepairPlanSHA256, planRef.Summary) {
		return ref, fmt.Errorf("review scope plan revision differs from approved plan")
	}
	checked, err := verifyOptionalCapturedScope(ctx, req, scope, data)
	if err != nil || checked {
		return ref, err
	}
	root := bugEvidenceProject(req)
	if err := bugScopeCandidateVerifier(req.Gate)(ctx, root, data); err != nil {
		return ref, fmt.Errorf("review candidate is stale or invalid: %w", err)
	}
	return ref, nil
}

func bugScopeCandidateVerifier(gate string) func(context.Context, string, []byte) error {
	if gate == "qa" {
		return verifyRetainedBugCandidate
	}
	return verifyBugCandidate
}

func verifyOptionalCapturedScope(ctx context.Context, req gatepersist.Request, scope bugCandidateScope, data []byte) (bool, error) {
	if req.Gate == "code_review" && scope.Source != nil {
		digest, err := boundCaptureDigest(req, scope, data)
		if err != nil {
			return true, err
		}
		if digest != "" {
			return true, verifyCapturedCandidate(ctx, req, scope, data)
		}
	}
	return false, nil
}
