package sharkdata

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func sharkdataFilePath(t *testing.T, name string) string {
	t.Helper()
	_, thisFile, _, ok := runtime.Caller(0)
	require.True(t, ok)
	return filepath.Join(filepath.Dir(thisFile), name)
}

func writeRosterCapabilityProfile(t *testing.T, root, profile string) {
	t.Helper()
	rosterPath := filepath.Join(root, SharkDataDirName, filepath.FromSlash(sharkAttackRosterPath))
	data, err := os.ReadFile(rosterPath)
	require.NoError(t, err)
	content := string(data)
	target := "    capability_profile: deep\n"
	require.Contains(t, content, target)
	updated := strings.Replace(content, target, "    capability_profile: "+profile+"\n", 1)
	require.NoError(t, os.WriteFile(rosterPath, []byte(updated), 0o644))
}

func TestTC26b_RosterCapabilityProfileUsesModelClassAndKeepsD008(t *testing.T) {
	for _, valid := range []string{"deep", "balanced", "fast"} {
		t.Run("accepts_"+valid, func(t *testing.T) {
			root := t.TempDir()
			_, err := Init(root)
			require.NoError(t, err)
			writeRosterCapabilityProfile(t, root, valid)

			report, err := Validate(root)
			require.NoError(t, err)
			assert.False(t, report.HasErrors(), "profile %q must validate: %+v", valid, report.Issues)
		})
	}

	t.Run("rejects_unknown_profile", func(t *testing.T) {
		root := t.TempDir()
		_, err := Init(root)
		require.NoError(t, err)
		writeRosterCapabilityProfile(t, root, "turbo")

		report, err := Validate(root)
		require.NoError(t, err)
		assert.True(t, report.HasErrors(), "unknown capability_profile must fail validation")
		assertReportHasErrorContaining(t, report, "capability_profile")
	})

	t.Run("no_private_map_and_d008_comment_preserved", func(t *testing.T) {
		refsBytes, err := os.ReadFile(sharkdataFilePath(t, "validate_refs.go"))
		require.NoError(t, err)
		refsSrc := string(refsBytes)
		assert.NotContains(t, refsSrc, "sharkAttackValidCapabilityProfiles",
			"private capability profile map must be removed in favor of internal/modelclass")
		assert.Contains(t, refsSrc, "D-008", "D-008 non-authority comment must stay in validate_refs.go")
		assert.Contains(t, refsSrc, "grants no selection, claim", "D-008 non-authority sentence must stay intact")

		tmplBytes, err := os.ReadFile(sharkdataFilePath(t, "validate_templates.go"))
		require.NoError(t, err)
		tmplSrc := string(tmplBytes)
		assert.Contains(t, tmplSrc, "modelclass.IsValid",
			"validate_templates.go must validate capability_profile via modelclass.IsValid")
	})
}
