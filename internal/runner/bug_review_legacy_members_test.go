package runner

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/stretchr/testify/require"
)

func TestTC003ReceiptReconstructionRejectsAmbiguousLegacyPackets(t *testing.T) {
	for _, kind := range []string{"clean", "bug_review_angles", "bug_review_decisions"} {
		t.Run(kind, func(t *testing.T) {
			req := tc003CoverageFixture(t, true)
			if kind != "clean" {
				req = tc003AmbiguousLegacyEvidence(t, req, kind)
			}
			_, err := coverageRecordFromEvidence(req)
			if kind == "clean" {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, "duplicate")
			}
		})
	}
}

func tc003AmbiguousLegacyEvidence(t *testing.T, req gatepersist.Request, target string) gatepersist.Request {
	t.Helper()
	root := filepath.Dir(filepath.Dir(filepath.Dir(req.RunDir)))
	var envelope map[string]any
	require.NoError(t, json.Unmarshal(req.EnvelopeJSON, &envelope))
	refs := envelope["evidence"].([]any)
	hashes := map[string]string{}
	for _, item := range refs {
		ref := item.(map[string]any)
		kind := ref["kind"].(string)
		if kind != "bug_review_angles" && kind != "bug_review_decisions" {
			continue
		}
		path := filepath.Join(root, ref["pointer"].(string))
		data, err := os.ReadFile(path)
		require.NoError(t, err)
		if kind == target {
			original := `"related_files":["lib.go"]`
			mutated := strings.Replace(string(data), original, `"related_files":["lib.go"],"related_files":[]`, 1)
			require.NotEqual(t, string(data), mutated)
			data = []byte(mutated)
			require.NoError(t, os.WriteFile(path, data, 0600))
		}
		hashes[kind] = fmt.Sprintf("%x", sha256.Sum256(data))
		ref["summary"] = "sha256:" + hashes[kind]
	}
	tc003RewriteReport(t, root, refs, hashes["bug_review_angles"], hashes["bug_review_decisions"])
	data, err := json.Marshal(envelope)
	require.NoError(t, err)
	req.EnvelopeJSON = data
	digest, err := gaterun.ComputeOperationDigest("B001", "bug", "code_review", "code_review", data)
	require.NoError(t, err)
	require.NoError(t, os.Remove(filepath.Join(req.RunDir, "identity.json")))
	_, err = gaterun.CreateIdentity(req.RunDir, gaterun.RunIdentity{RunID: req.RunID, EntityKey: "B001", EntityType: "bug", SourceStatus: "code_review", Gate: "code_review", OperationDigest: digest})
	require.NoError(t, err)
	return req
}
