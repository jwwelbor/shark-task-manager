package runner

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// A reply that two readers could route differently must not route at all.
func TestTC003WorkerReplyDecodesRejectEquivalentMembers(t *testing.T) {
	_, _, err := recommendedOutcome(`{"outcome":"fail","OUTCOME":"pass"}`)
	require.ErrorContains(t, err, "JSON member")

	_, err = parseQuestionResponseHandoff(questionResponseHandoffPrefix +
		`{"summary":"a","Summary":"b","evidence_pointer":"p"}`)
	require.ErrorContains(t, err, "JSON member")
}
