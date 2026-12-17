// Package contracts exercises the public seams shared by E38-F04 consumers.
package contracts

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/sharkdata"
	"github.com/jwwelbor/shark-task-manager/internal/templates"
	"github.com/stretchr/testify/require"
)

// TestTC004_X05EmbeddedSkillOverrideIsReplaceOnly proves the E32 resolution
// path installs shark-attack, replaces only its selected entrypoint, and keeps
// an unrelated embedded skill resolvable.
func TestTC004_X05EmbeddedSkillOverrideIsReplaceOnly(t *testing.T) {
	projectRoot := t.TempDir()
	_, err := sharkdata.Init(projectRoot)
	require.NoError(t, err)
	dataRoot := filepath.Join(projectRoot, sharkdata.SharkDataDirName)
	resolver := templates.NewIncludeResolver(dataRoot)

	defaultSkill, err := resolver.Resolve("{{include: skills/shark-attack/SKILL.md}}")
	require.NoError(t, err)
	require.Contains(t, defaultSkill, "chair-led council")

	overridePath := filepath.Join(dataRoot, "overrides", "skills", "shark-attack", "SKILL.md")
	require.NoError(t, os.MkdirAll(filepath.Dir(overridePath), 0o755))
	const override = "# Private shark-attack override\n"
	require.NoError(t, os.WriteFile(overridePath, []byte(override), 0o644))

	overriddenSkill, err := resolver.Resolve("{{include: skills/shark-attack/SKILL.md}}")
	require.NoError(t, err)
	require.Equal(t, override, overriddenSkill)

	unrelatedSkill, err := resolver.Resolve("{{include: skills/quality/SKILL.md}}")
	require.NoError(t, err)
	require.NotEqual(t, override, unrelatedSkill)
	require.Contains(t, unrelatedSkill, "Quality")
}
