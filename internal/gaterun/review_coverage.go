package gaterun

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
)

// ReviewCoverage is a parent-recorded validation of one complete review.
// It is evidence only: callers must also verify the matching applied transition.
type ReviewCoverage struct {
	Version         int    `json:"version"`
	EntityKey       string `json:"entity_key"`
	EntityType      string `json:"entity_type"`
	Gate            string `json:"gate"`
	Outcome         string `json:"outcome"`
	SourceStatus    string `json:"source_status"`
	RunID           string `json:"run_id"`
	OperationDigest string `json:"operation_digest"`
	Baseline        string `json:"baseline"`
	PlanDigest      string `json:"plan_digest"`
	CandidateCommit string `json:"candidate_commit"`
	CandidateTree   string `json:"candidate_tree"`
	DiffDigest      string `json:"diff_digest"`
	ScopeDigest     string `json:"scope_digest"`
	CaptureDigest   string `json:"capture_digest,omitempty"`
	AnglesDigest    string `json:"angles_digest"`
	DecisionsDigest string `json:"decisions_digest"`
}

func (c ReviewCoverage) validate() error {
	if c.CaptureDigest != "" && !coverageHash(c.CaptureDigest, 64) {
		return fmt.Errorf("gaterun: invalid capture receipt digest")
	}
	if !c.validIdentity() {
		return fmt.Errorf("gaterun: invalid review coverage identity")
	}
	for _, hash := range []string{c.OperationDigest, c.PlanDigest, c.DiffDigest, c.ScopeDigest, c.AnglesDigest, c.DecisionsDigest} {
		if !coverageHash(hash, 64) {
			return fmt.Errorf("gaterun: invalid review coverage digest")
		}
	}
	for _, hash := range []string{c.Baseline, c.CandidateCommit, c.CandidateTree} {
		if !coverageHash(hash, 40) && !coverageHash(hash, 64) {
			return fmt.Errorf("gaterun: invalid review coverage object identity")
		}
	}
	return nil
}

func (c ReviewCoverage) validIdentity() bool {
	return c.Version == 1 && c.EntityKey != "" && c.EntityType == "bug" && c.Gate == "code_review" && c.SourceStatus == c.Gate && c.RunID != "" && c.Outcome != ""
}

func coverageHash(value string, length int) bool {
	if len(value) != length {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

// CreateReviewCoverage retains the parent validation once for the run.
func CreateReviewCoverage(dir string, record ReviewCoverage) (bool, error) {
	if err := record.validate(); err != nil {
		return false, err
	}
	data, err := json.Marshal(record)
	if err != nil {
		return false, fmt.Errorf("gaterun: marshal review coverage: %w", err)
	}
	return createOnceSidecar(dir, "review-coverage.json", ".review-coverage-", data)
}

// ReadReviewCoverage reads a retained record without following symlinks.
func ReadReviewCoverage(dir string) (*ReviewCoverage, bool, error) {
	data, exists, err := readOnceSidecar(dir, "review-coverage.json")
	if err != nil || !exists {
		return nil, exists, err
	}
	var record ReviewCoverage
	if err := json.Unmarshal(data, &record); err != nil {
		return nil, true, fmt.Errorf("gaterun: decode review coverage: %w", err)
	}
	if err := record.validate(); err != nil {
		return nil, true, err
	}
	return &record, true, nil
}
