package gatepersist

import "github.com/jwwelbor/shark-task-manager/internal/gaterun"

// requestOperationDigest is the operation digest of a request: its bound
// identity, envelope and plan provenance, and a selected non-bug checkout
// binding when the request carries one.
func requestOperationDigest(req Request) (string, error) {
	digest, err := gaterun.ComputeBoundOperationDigest(req.EntityKey, string(req.EntityType), req.SourceStatus, req.Gate, req.EnvelopeJSON, req.PlanRoot, req.PlanCommit, req.PlanBlob)
	if err != nil {
		return "", err
	}
	return gaterun.BindSelectedCheckout(digest, req.EvidenceRoot)
}
