package runner

// TC-C05, TC-C06, TC-C07: what makes two pieces of evidence, or two checkouts,
// equal.

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const equalityEnvelope = `{"evidence":[{"kind":"bug_parent_triage_observation","pointer":".shark/runs/run-a/triage.json","summary":"sha256:%064d"}],"gate_result":{"schema_version":1,"summary":"one\ntwo","findings":[{"severity":"major","class_key":"C","class_statement":"s","fingerprint":"f","disposition":"open"}]}}`

func TestB092_C05_C06_StructuredEvidenceFields(t *testing.T) {
	route := reworkRoute{outcome: "fail", role: gateRole, configured: "development", applied: "development"}
	digest := func(envelope string) string {
		got, err := gateEvidenceDigest([]byte(envelope), route, "run-a")
		require.NoError(t, err)
		return got
	}
	base := fmt.Sprintf(equalityEnvelope, 1)
	assert.Equal(t, digest(base), digest(strings.Replace(base, `one\ntwo`, `one\r\ntwo`, 1)), "line endings")
	for name, changed := range map[string]string{
		"observation digest at the same path": fmt.Sprintf(equalityEnvelope, 2),
		"severity":                            strings.Replace(base, `"major"`, `"minor"`, 1),
		"disposition":                         strings.Replace(base, `"open"`, `"fixed"`, 1),
		"finding statement":                   strings.Replace(base, `"class_statement":"s"`, `"class_statement":"t"`, 1),
	} {
		assert.NotEqual(t, digest(base), digest(changed), name)
	}
	_, err := gateEvidenceDigest([]byte(strings.Replace(base, fmt.Sprintf("sha256:%064d", 1), "", 1)), route, "run-a")
	assert.ErrorContains(t, err, "content digest")
}

func TestB092_C05_C06_ReplyEvidenceText(t *testing.T) {
	route := reworkRoute{outcome: "fail", role: legacyRole, configured: "draft"}
	digest := func(reply string) string {
		got, err := replyEvidenceDigest(reply, route)
		require.NoError(t, err)
		return got
	}
	base := digest("first\nsecond\nRECOMMENDED OUTCOME: fail")
	assert.Equal(t, base, digest("\nfirst  \r\nsecond\t\r\nRecommended outcome: fail\r\n"))
	assert.NotEqual(t, base, digest("second\nfirst\nRECOMMENDED OUTCOME: fail"), "line order")
	withField := digest("first\n{\"outcome\":\"fail\",\"detail\":\"a\"}")
	assert.NotEqual(t, withField, digest("first\n{\"outcome\":\"fail\",\"detail\":\"b\"}"), "JSON field")
}

func TestB092_C07_CandidateRuntimeOutputAndNames(t *testing.T) {
	root := reworkRepo(t)
	base := candidateDigestForTest(t, root)
	reworkWrite(t, root, ".shark/runs/run-a/result.json", "{}")
	reworkGit(t, root, "worktree", "add", "-q", "--detach", filepath.Join(root, DefaultWorktreeBaseDir, "child"))
	assert.Equal(t, base, candidateDigestForTest(t, root), "runner-owned paths")
	reworkWrite(t, root, ".shark/other.txt", "x")
	other := candidateDigestForTest(t, root)
	assert.NotEqual(t, base, other, "other content under .shark")
	reworkWrite(t, root, "odd name\n\"quoted\".txt", "x")
	assert.NotEqual(t, other, candidateDigestForTest(t, root))
}

func TestB092_C07_CandidateBounds(t *testing.T) {
	root := reworkRepo(t)
	reworkWrite(t, root, "new.txt", strings.Repeat("x", 4096))
	opts := RunOptions{ProjectRoot: root, WorkingDir: root}
	pin := pinCheckout(root)
	defer pin.close()

	limits := defaultCandidateLimits
	limits.totalBytes = 2048
	_, err := boundedCandidateDigest(context.Background(), opts, pin, limits)
	assert.ErrorIs(t, err, errCandidateTooLarge)

	limits = defaultCandidateLimits
	limits.elapsed = time.Nanosecond
	_, err = boundedCandidateDigest(context.Background(), opts, pin, limits)
	assert.ErrorIs(t, err, context.DeadlineExceeded)
}
