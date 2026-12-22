package sharkdata

// Work-item scope, complexity tiers and sizes each have one definition, in
// skills/assessment/. Copies drifted apart before: assessment and research
// scored the same feature differently, and COMPLEX work skipped QA.

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	sizingHome = "skills/assessment/references/work-item-sizing.md"
	tiersHome  = "skills/assessment/references/complexity-tiers.md"
)

var singleDefinitions = []struct {
	name, home string
	copied     *regexp.Regexp
}{
	// A size label or point value beside an amount of time is a copied scale row.
	{"size scale", sizingHome, regexp.MustCompile(`(?i)\b(XS|XL|XXL)\b.*\d\s*\+?\s*(min|minute|h|hr|hour|day)s?\b`)},
	{"tier meaning", tiersHome, regexp.MustCompile(`(?i)snow[- ]shovel|ikea[- ]furniture|heart[- ]surgery`)},
	{"tier score", tiersHome, regexp.MustCompile(`(?i)(SIMPLE|STANDARD|COMPLEX)\b.*(\bscore|\d+\s*/\s*27|\b\d+\s*[-–]\s*\d+\s*(points|pts))|\b0\s*[-–]\s*\d+\s*=\s*SIMPLE`)},
}

// definitionReaders returns every instruction file that could hold a copy,
// keyed by its path from the repository root or the bundle root.
func definitionReaders(t *testing.T) map[string]string {
	t.Helper()
	files := map[string]string{}
	add := func(root, prefix string) {
		require.NoError(t, filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return err
			}
			if ext := filepath.Ext(path); ext != ".md" && ext != ".yaml" {
				return nil
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(root, path)
			files[prefix+filepath.ToSlash(rel)] = string(data)
			return err
		}))
	}
	add("default_data", "")
	add("../../skills", "host:skills/")
	add("../../docs/cli-reference", "docs/cli-reference/")
	add("../../.claude/rules", ".claude/rules/")
	return files
}

func copiedDefinitions(files map[string]string) []string {
	var copies []string
	for path, content := range files {
		for _, definition := range singleDefinitions {
			if path == definition.home {
				continue
			}
			for _, line := range strings.Split(content, "\n") {
				if definition.copied.MatchString(line) {
					copies = append(copies, path+": "+definition.name+": "+strings.TrimSpace(line))
				}
			}
		}
	}
	return copies
}

func TestSizeAndTierAreDefinedOnce(t *testing.T) {
	files := definitionReaders(t)
	require.Contains(t, files, sizingHome)
	require.Contains(t, files, tiersHome)
	assert.Empty(t, copiedDefinitions(files), "link to or include the assessment reference instead of copying it")
}

// The guard must catch the copies that existed before consolidation.
func TestSingleDefinitionGuardCatchesKnownCopies(t *testing.T) {
	for _, line := range []string{
		"- 1 / XS  — atomic update, direct verification (<5 min)",
		"| **XXL** | 13 | > 7 days | **MUST BE DECOMPOSED.** |",
		"- **heart-surgery** (significant architectural impact) — full PRD",
		"TIER: 0-6=SIMPLE, 7-15=STANDARD, 16+=COMPLEX",
		"**SIMPLE tier (complexity score 0-3):**",
	} {
		assert.NotEmpty(t, copiedDefinitions(map[string]string{"prompts/x.md": line}), line)
	}
}

// A definition that no step reads is dead weight: most of this skill was once
// unreachable from any workflow.
func TestEveryAssessmentFileIsUsedByAWorkflow(t *testing.T) {
	files := definitionReaders(t)
	for path := range files {
		if !strings.HasPrefix(path, "skills/assessment/") || path == "skills/assessment/SKILL.md" {
			continue
		}
		used := false
		for reader, content := range files {
			if strings.HasPrefix(reader, "prompts/") || strings.HasPrefix(reader, "host:skills/") {
				used = used || strings.Contains(content, path) ||
					strings.Contains(content, "assessment "+strings.TrimPrefix(path, "skills/assessment/"))
			}
		}
		assert.True(t, used, "%s is not read by any prompt or Rider file", path)
	}
}
