package runner

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// A collapsed member silently drops a carried unit's inputs, which would grant
// carry for a dependency nobody checked.
func TestTC003UnitManifestRejectsDuplicateMembers(t *testing.T) {
	for name, manifest := range map[string]string{
		"later wins":   `{"a":[{"version":2,"path":"a.go","inputs":["dep.go"],"inputs":[]}]}`,
		"case variant": `{"a":[{"version":2,"path":"a.go","inputs":[],"Inputs":["dep.go"]}]}`,
		"angle":        `{"a":[{"version":2,"path":"a.go","inputs":["dep.go"]}],"a":[]}`,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := parsePreviewProposals([]byte(manifest))
			require.Error(t, err)
		})
	}
}
