package commands

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/templates"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCrossFeatureInteractionLifecyclePrompts(t *testing.T) {
	promptsDir := findRepoPromptsDir(t)
	renderer, err := templates.NewOrchestratorRenderer(promptsDir)
	require.NoError(t, err, "shipped prompts must parse with includes resolved")

	vars := goldenVars()

	for _, tc := range crossFeaturePromptCases {
		t.Run(tc.name, func(t *testing.T) {
			rendered, err := renderer.Render(tc.tmpl, vars)
			require.NoError(t, err, "render %s", tc.tmpl)
			for _, want := range tc.want {
				require.Contains(t, rendered, want)
			}
		})
	}
}

// TestE34F03PromptBundleAndReferences keeps this prompt-only feature focused on
// mechanical bundle integrity. It verifies that the altered templates render
// through the shipped renderer and that the feature's documented handoff files
// exist; policy wording remains a human-review concern.
func TestE34F03PromptBundleAndReferences(t *testing.T) {
	promptsDir := findRepoPromptsDir(t)
	renderer, err := templates.NewOrchestratorRenderer(promptsDir)
	require.NoError(t, err, "shipped prompts must parse with includes resolved")

	for _, tmpl := range []string{
		"epic/design.md",
		"epic/decomposition.md",
		"epic/feature_review.md",
		"feature/specification.md",
		"feature/task_generation.md",
		"feature/task_review.md",
		"feature/code_review.md",
		"feature/qa.md",
		"feature/test_planning.md",
	} {
		t.Run("render "+tmpl, func(t *testing.T) {
			_, err := renderer.Render(tmpl, goldenVars())
			require.NoError(t, err)
		})
	}

	repoRoot := findRepoRootForInteractionTest(t)
	for _, path := range []string{
		filepath.Join(repoRoot, "docs", "plan", "E34-prompt-and-skill-improvements", "E34-interaction-map.md"),
		filepath.Join(repoRoot, "docs", "plan", "E34-prompt-and-skill-improvements", "E34-F03-deliverable-feature-decomposition-and-staged-integ", "feature.md"),
		filepath.Join(repoRoot, "docs", "plan", "E34-prompt-and-skill-improvements", "E34-F02-evidence-based-demo-script-skill", "feature.md"),
	} {
		t.Run("reference exists "+filepath.Base(path), func(t *testing.T) {
			info, err := os.Stat(path)
			require.NoError(t, err)
			require.False(t, info.IsDir())
		})
	}
}

// TestE34F04QuestionManagementPromptReferences reads shipped decision producers
// and rendered prompts. TC-002 and TC-003 are finite content contracts, so
// they must not emulate Question lifecycle policy.
func TestE34F04QuestionManagementPromptReferences(t *testing.T) {
	repoRoot := findRepoRootForInteractionTest(t)

	for _, tc := range questionProducerCases {
		t.Run(tc.name, func(t *testing.T) {
			body, err := os.ReadFile(filepath.Join(repoRoot, tc.path))
			require.NoError(t, err)
			content := string(body)
			require.Contains(t, content, "skills/question-management/SKILL.md")
			require.Contains(t, content, tc.cue)
			require.Contains(t, content, "non-material rationale")
			assert.NotContains(t, content, "shark question resolve")
			assert.NotContains(t, content, "--type=question_blocks")
		})
	}

	promptsDir := findRepoPromptsDir(t)
	renderer, err := templates.NewOrchestratorRenderer(promptsDir)
	require.NoError(t, err)
	for _, tmpl := range []string{
		"epic/refinement.md",
		"epic/design.md",
		"feature/specification.md",
	} {
		t.Run("render "+tmpl, func(t *testing.T) {
			rendered, err := renderer.Render(tmpl, goldenVars())
			require.NoError(t, err)
			require.Contains(t, rendered, "skills/question-management/SKILL.md")
			require.Contains(t, rendered, "linked Q###")
		})
	}
}

// TestE34F02DemoRiderProcedure guards the documented
// content contract for the explicit, host-local demo action. It intentionally
// checks shipped procedure text rather than inventing a runtime policy engine.
func TestE34F02DemoRiderProcedure_TC001_TC005_TC007_TC008(t *testing.T) {
	repoRoot := findRepoRootForInteractionTest(t)
	paths := map[string]string{
		"rider router":   filepath.Join(repoRoot, "skills", "shark-rider", "SKILL.md"),
		"static help":    filepath.Join(repoRoot, "skills", "shark-rider", "verbs", "help.md"),
		"demo procedure": filepath.Join(repoRoot, "skills", "shark-rider", "verbs", "demo.md"),
	}

	contents := make(map[string]string, len(paths))
	for name, path := range paths {
		body, err := os.ReadFile(path)
		require.NoError(t, err, "%s should be shipped", name)
		contents[name] = string(body)
	}

	for name, want := range demoProcedurePhrases {
		t.Run(name, func(t *testing.T) {
			for _, expected := range want {
				require.Contains(t, contents[name], expected)
			}
		})
	}

	// The procedure may mention prohibited operations in prose, so inspect only
	// executable examples. This guards the Mode-3 boundary without turning the
	// content test into a runtime policy engine.
	demoProcedure := contents["demo procedure"]
	require.NotContains(t, demoProcedure, "shark create note <key>",
		"epic and feature registration must not regain the generic reference-note command")
	commandBlocks := regexp.MustCompile("(?s)```bash\\n(.*?)```").FindAllStringSubmatch(demoProcedure, -1)
	require.NotEmpty(t, commandBlocks)
	commands := make([]string, 0)
	for _, block := range commandBlocks {
		for _, line := range strings.Split(block[1], "\n") {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "shark ") {
				commands = append(commands, line)
			}
		}
	}

	for _, command := range commands {
		for _, forbidden := range []string{
			"shark demo", "shark claim", "shark status", "shark approve",
			"shark provision", "shark create task", "shark create bug",
		} {
			require.NotContains(t, command, forbidden, "demo procedure command %q must preserve its Mode-3 boundary", command)
		}
	}
}

// TestE34F02DemoTargetSetIsClosed is a structural guard from the round-2
// code-review rework: the shipped demo target set (epic, feature, sprint)
// must stay identical everywhere it is documented — including the E34-F02
// planning docs (feature.md/spec.md) that originally lagged the shipped
// content and caused the kickback. It extracts the exact target token list
// from every usage line rather than doing a substring Contains check, so a
// future undocumented 4th target fails this test instead of silently
// drifting past it, and a future edit to the shipped content that isn't
// mirrored into spec.md/feature.md fails too.
//
// Round-3 rework: feature.md's own Solution paragraph documents the demo
// usage line (`/shark-rider demo <epic-key|feature-key|sprint-key> [--draft]`), so
// feature.md is registered in the paths map below like every other shipped
// usage-line location, instead of being checked only by narrow prose
// substrings. feature.md also carries five additional two-target prose
// statements (description, Impact bullet, Story 1, REQ-F-001 usage example,
// Scenario 2) that predate the sprint-target addition and don't match the
// `demo <...> [--draft]` usage-line shape; those are guarded individually
// below so each one fails independently if it regresses to the old
// epic/feature-only wording. feature.md:86 ("discovered from the relevant
// epic or feature") is intentionally excluded — spec.md:84 deliberately
// scopes related-docs discovery to epic/feature only, and Scenario 3's
// "default feature and epic workflows" (line 124) is about workflow-status
// mechanics, not the demo target set, so it is excluded too.
func TestE34F02DemoTargetSetIsClosed(t *testing.T) {
	repoRoot := findRepoRootForInteractionTest(t)
	featureDir := filepath.Join(repoRoot, "docs", "plan", "E34-prompt-and-skill-improvements", "E34-F02-evidence-based-demo-script-skill")
	featureMDPath := filepath.Join(featureDir, "feature.md")
	paths := map[string]string{
		"demo procedure": filepath.Join(repoRoot, "skills", "shark-rider", "verbs", "demo.md"),
		"rider router":   filepath.Join(repoRoot, "skills", "shark-rider", "SKILL.md"),
		"static help":    filepath.Join(repoRoot, "skills", "shark-rider", "verbs", "help.md"),
		"feature spec":   filepath.Join(featureDir, "spec.md"),
		"feature doc":    featureMDPath,
	}

	wantTargets := []string{"epic-key", "feature-key", "sprint-key"}
	usageRe := regexp.MustCompile(`demo <([a-zA-Z0-9|-]+)> \[--draft\]`)

	for name, path := range paths {
		t.Run(name, func(t *testing.T) {
			body, err := os.ReadFile(path)
			require.NoError(t, err, "%s should be shipped", name)
			matches := usageRe.FindAllStringSubmatch(string(body), -1)
			require.NotEmpty(t, matches, "%s must document the demo usage line", name)
			for _, m := range matches {
				targets := strings.Split(m[1], "|")
				assert.Equal(t, wantTargets, targets,
					"%s documents a demo target set that no longer matches the closed epic/feature/sprint set", name)
			}
		})
	}

	// The per-verb static help entry and the demo-script skill's purpose
	// line also name the target set in prose; guard those independently so
	// a prose-only drift (no usage-line change) is caught too.
	helpBody, err := os.ReadFile(paths["static help"])
	require.NoError(t, err)
	require.Contains(t, string(helpBody), "Prepare an evidence-based demo for an epic, feature, or sprint.")

	skillBody, err := os.ReadFile(filepath.Join(repoRoot, "internal", "sharkdata", "default_data", "skills", "demo-script", "SKILL.md"))
	require.NoError(t, err, "demo-script skill should be shipped")
	normalizedSkill := regexp.MustCompile(`\s+`).ReplaceAllString(string(skillBody), " ")
	require.Contains(t, normalizedSkill, "for an epic, feature, or sprint.")

	assertFeatureDocDemoTargets(t, featureMDPath)
}

// assertFeatureDocDemoTargets guards the prose-only target statements.
func assertFeatureDocDemoTargets(t *testing.T, featureMDPath string) {
	t.Helper()
	// feature.md's usage-line Solution paragraph is covered structurally by
	// the paths-map loop above. The remaining prose-only two-target
	// statements don't match the `demo <...> [--draft]` usage-line shape, so
	// guard each site independently: current wording must be present, and
	// the pre-fix old-scope wording must be absent. This is the exact set
	// of six sites fixed in the round-3 rework (feature.md lines 5, 27, 30,
	// 41, 69, 118); line 27 is re-asserted here too since the usage-line
	// regex only checks the target tokens, not the surrounding sentence.
	featureBody, err := os.ReadFile(featureMDPath)
	require.NoError(t, err, "feature.md should be shipped")
	featureMD := string(featureBody)

	for _, site := range demoTargetSites {
		t.Run("feature.md: "+site.label, func(t *testing.T) {
			assert.Contains(t, featureMD, site.want,
				"feature.md must document the closed epic/feature/sprint scope at %s", site.label)
			assert.NotContains(t, featureMD, site.avoid,
				"feature.md must not regress to the old epic/feature-only scope at %s", site.label)
		})
	}

	// feature.md line 44 already documented the correct closed set before
	// this rework; keep guarding it so a future edit can't narrow it back.
	require.Contains(t, featureMD, "accepts epic, feature, or sprint keys")
	require.NotContains(t, featureMD, "accepts only epic or feature keys")

	// feature.md:86 ("discovered from the relevant epic or feature") is a
	// deliberate, correct epic/feature-only scoping of related-docs
	// discovery per spec.md:84 — not a defect, and intentionally NOT
	// asserted against here.
}

func TestSolutionWalkthroughRiderProcedure(t *testing.T) {
	repoRoot := findRepoRootForInteractionTest(t)
	paths := map[string]string{
		"rider router": filepath.Join(repoRoot, "skills", "shark-rider", "SKILL.md"),
		"static help":  filepath.Join(repoRoot, "skills", "shark-rider", "verbs", "help.md"),
		"procedure":    filepath.Join(repoRoot, "skills", "shark-rider", "verbs", "walkthrough.md"),
	}

	contents := make(map[string]string, len(paths))
	for name, path := range paths {
		body, err := os.ReadFile(path)
		require.NoError(t, err, "%s should be shipped", name)
		contents[name] = string(body)
	}

	for name, want := range walkthroughPhrases {
		t.Run(name, func(t *testing.T) {
			for _, expected := range want {
				require.Contains(t, contents[name], expected)
			}
		})
	}
	for _, forbidden := range []string{
		"shark question resolve", "shark question withdraw", "shark question supersede",
	} {
		assert.NotContains(t, contents["procedure"], forbidden)
	}
}

func TestPortfolioBreakdownRiderProcedure(t *testing.T) {
	repoRoot := findRepoRootForInteractionTest(t)
	paths := map[string]string{
		"rider router": filepath.Join(repoRoot, "skills", "shark-rider", "SKILL.md"),
		"static help":  filepath.Join(repoRoot, "skills", "shark-rider", "verbs", "help.md"),
		"procedure":    filepath.Join(repoRoot, "skills", "shark-rider", "verbs", "breakdown.md"),
	}

	contents := make(map[string]string, len(paths))
	for name, path := range paths {
		body, err := os.ReadFile(path)
		require.NoError(t, err, "%s should be shipped", name)
		contents[name] = string(body)
	}

	for name, want := range breakdownPhrases {
		t.Run(name, func(t *testing.T) {
			for _, expected := range want {
				require.Contains(t, contents[name], expected)
			}
		})
	}

	for _, forbidden := range []string{
		"--create",
		"proposal mode",
		"create mode",
		"shark sprint velocity --json",
		"### Likely feature slices",
		"Target feature sizes",
		"First sprint-ready target",
	} {
		require.NotContains(t, contents["procedure"], forbidden)
	}
}

func TestCrossEpicIntegrationLifecyclePrompts(t *testing.T) {
	promptsDir := findRepoPromptsDir(t)
	renderer, err := templates.NewOrchestratorRenderer(promptsDir)
	require.NoError(t, err, "shipped prompts must parse with includes resolved")

	vars := goldenVars()

	for _, tc := range crossEpicPromptCases {
		t.Run(tc.name, func(t *testing.T) {
			rendered, err := renderer.Render(tc.tmpl, vars)
			require.NoError(t, err, "render %s", tc.tmpl)
			for _, want := range tc.want {
				require.Contains(t, rendered, want)
			}
		})
	}
}

func TestInteractionMapTemplateIsShippedWithSpecificationWritingSkill(t *testing.T) {
	promptsDir := findRepoPromptsDir(t)
	dataRoot := filepath.Dir(promptsDir)
	templatePath := filepath.Join(dataRoot, "skills", "specification-writing", "context", "interaction-map-template.md")

	body, err := os.ReadFile(templatePath)
	require.NoError(t, err, "interaction map template should be shipped with default shark-data")

	content := string(body)
	for _, want := range []string{
		"| ID | Producer feature | Consumer feature(s) | Shape | Payload | Style |",
		"I-##",
		"architecture.md",
		"project-management workflow",
	} {
		require.Truef(t, strings.Contains(content, want), "template missing %q", want)
	}
}

func TestCrossEpicIntegrationMapTemplates(t *testing.T) {
	repoRoot := findRepoRootForInteractionTest(t)
	for _, tc := range crossEpicTemplateCases {
		t.Run(tc.name, func(t *testing.T) {
			body, err := os.ReadFile(filepath.Join(repoRoot, tc.path))
			require.NoError(t, err, "%s should exist", tc.path)
			content := string(body)
			for _, want := range tc.want {
				require.Contains(t, content, want)
			}
		})
	}

	promptsDir := findRepoPromptsDir(t)
	dataRoot := filepath.Dir(promptsDir)
	skillTemplatePath := filepath.Join(dataRoot, "skills", "specification-writing", "context", "cross-epic-integration-map-template.md")
	body, err := os.ReadFile(skillTemplatePath)
	require.NoError(t, err, "cross-epic integration map template should be shipped with default shark-data")
	content := string(body)
	for _, want := range []string{
		"docs/product/cross-epic-integration-map.md",
		"`X-##` IDs are stable",
		"Use `X-##` only for cross-epic integrations",
		"Use `I-##` for cross-feature",
		"docs/product/progress.md",
	} {
		require.Contains(t, content, want)
	}
}

func findRepoRootForInteractionTest(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	require.NoError(t, err)
	dir := wd
	for {
		if isDirExist(filepath.Join(dir, "internal", "sharkdata", "default_data", "prompts")) {
			if _, err := os.Stat(filepath.Join(dir, "file_templates", "progress.md")); err == nil {
				return dir
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatalf("could not locate repo root walking up from %s", wd)
		}
		dir = parent
	}
}
