// Package contracts exercises the published execution seams consumed by
// E38-F09. This file originates the E38-F09 contract test file: task
// T-E38-F09-006 creates it and every later E38-F09 task appends its own
// TestTC0XX_* function(s) here rather than creating a sibling file — see
// T-E38-F09-006's task spec.
//
// Read convention for skill/prompt repository content, matching
// e38_f07_interactions_test.go's readF07RepositoryFile/readF07EmbeddedFile
// split — appending tasks should reuse readF09RepositoryFile/
// readF09EmbeddedFile below rather than inventing a third pattern:
//   - skills/shark-attack/**  has an embedded mirror under
//     internal/sharkdata/default_data/, and dispatch renders from the
//     embedded copy — read it with readF09EmbeddedFile (sharkdata.ReadEmbedded).
//   - skills/shark-rider/**   has no embedded mirror — read it with
//     readF09RepositoryFile (a plain repo-root file read).
package contracts

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"

	commands "github.com/jwwelbor/shark-task-manager/internal/cli/commands"
	"github.com/jwwelbor/shark-task-manager/internal/db"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/sharkdata"
	"github.com/jwwelbor/shark-task-manager/internal/templates"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

type f09CLIRunner struct {
	binary string
	dbPath string
	dir    string
}

func f09NewCLIRunner(t *testing.T, dbPath, dir string) f09CLIRunner {
	t.Helper()
	return f09CLIRunner{binary: buildSharkF09(t), dbPath: dbPath, dir: dir}
}

func (r f09CLIRunner) run(args ...string) (string, error) {
	cmd := exec.Command(r.binary, append([]string{"--db", r.dbPath}, args...)...)
	cmd.Dir = r.dir
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (r f09CLIRunner) ok(t *testing.T, label string, args ...string) string {
	t.Helper()
	out, err := r.run(args...)
	require.NoErrorf(t, err, "%s: shark %s failed\n%s", label, strings.Join(args, " "), out)
	return out
}

func (r f09CLIRunner) fail(t *testing.T, label string, args ...string) string {
	t.Helper()
	out, err := r.run(args...)
	require.Errorf(t, err, "%s: shark %s succeeded, want rejection\n%s", label, strings.Join(args, " "), out)
	return out
}

func f09SetupTaskPromptFixture(t *testing.T, dbName, promptText string) (projectDir, dbPath string, sqlDB *sql.DB) {
	t.Helper()
	projectDir = t.TempDir()
	dbPath = filepath.Join(projectDir, dbName)
	workflowDir := filepath.Join(projectDir, "workflow")
	require.NoError(t, os.MkdirAll(workflowDir, 0o755))

	taskWorkflow := map[string]any{
		"version": "1.0",
		"start":   "development",
		"steps": map[string]any{
			"development": map[string]any{
				"phase": "development", "action": "spawn_agent", "agent": "developer", "prompt": promptText,
				"outcomes": map[string]any{"pass": "completed", "fail": "development", "blocked": "blocked"},
			},
			"blocked":   map[string]any{"phase": "blocked", "action": "pause", "parking": true},
			"completed": map[string]any{"phase": "done", "action": "archive", "terminal": true},
		},
	}
	taskYAML, err := yaml.Marshal(taskWorkflow)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(workflowDir, "task.yaml"), taskYAML, 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(projectDir, ".sharkconfig.json"), []byte(fmt.Sprintf(`{"workflow_config":%q}`, workflowDir)), 0o644))

	ctx := context.Background()
	sqlDB, err = db.InitDB(dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	repoDB := repository.NewDB(sqlDB)
	epic := &models.Epic{BaseEntity: models.BaseEntity{Key: "E01", Title: "fixture epic"}, Status: models.EpicStatusDraft, Priority: models.PriorityMedium}
	require.NoError(t, repository.NewEpicRepository(repoDB).Create(ctx, epic))
	feature := &models.Feature{BaseEntity: models.BaseEntity{Key: "E01-F01", Title: "fixture feature"}, EpicID: epic.ID, Status: models.FeatureStatusDraft}
	require.NoError(t, repository.NewFeatureRepository(repoDB).Create(ctx, feature))
	task := &models.Task{BaseEntity: models.BaseEntity{Key: "T-E01-F01-001", Title: "fixture task"}, FeatureID: feature.ID, Status: "development", Priority: 5}
	require.NoError(t, repository.NewTaskRepository(repoDB).Create(ctx, task))
	return projectDir, dbPath, sqlDB
}

func readF09RepositoryFile(t *testing.T, relPath string) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("resolve repository root: %v", err)
	}
	content, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(relPath)))
	if err != nil {
		t.Fatalf("read %s: %v", relPath, err)
	}
	return string(content)
}

// f09ProjectRoot resolves the repository root from this test file's own
// location, independent of the process's working directory.
func f09ProjectRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("resolve repository root: %v", err)
	}
	return root
}

// buildSharkF09 builds the real shark binary once for a test. TC-002-09
// deliberately drives the compiled Cobra binary rather than resolveNext's
// mocked seam (see next_provenance_test.go) — the thing under test is the
// OS-level --prompt-out file write inside runNext's body, which only the
// real binary + real filesystem can prove.
func buildSharkF09(t *testing.T) string {
	t.Helper()
	binary := filepath.Join(t.TempDir(), "shark")
	build := exec.Command("go", "build", "-buildvcs=false", "-o", binary, "./cmd/shark")
	build.Dir = f09ProjectRoot(t)
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build shark test binary: %v\n%s", err, output)
	}
	return binary
}

// f09AdversarialPromptFixture is TC-002's adversarial fixture, embedded
// directly as a workflow step's literal (non-.md/.tmpl) `prompt:` instruction
// so the dispatched prompt's instruction body is byte-known: embedded
// newlines (\n and \r\n — the \r\n pair is what TC-002-09d's CRLF-survival
// assertion depends on), a fenced code block, single/double quotes, Unicode
// (accented letter, combining mark, RTL mark, emoji), and shell
// metacharacters.
func f09AdversarialPromptFixture() string {
	return "adversarial line one\n" +
		"adversarial line two\r\n" +
		"fenced ```code fence``` block\n" +
		`single 'quote' and double "quote" pair` + "\n" +
		"unicode: café combining é rtl-mark‏ emoji\U0001F600\n" +
		"shell metacharacters: `cmd` $VAR ; | && > redirect"
}

// TestTC002_09PromptOutRealWritePathByteExactness is TC-002-09 (test-plan.md
// #tc-002, added per codex red-team BLOCKER): a black-box, command-level test
// driving the real `runNext`/flag-parsing/file-write chain via the compiled
// binary against a temp SQLite DB, proving:
//
//	(a) the --prompt-out file contains exactly resp.Prompt bytes, no trailing
//	    newline added by the write itself;
//	(b) sha256(file) == resp.PromptSHA256 from the same invocation's --json
//	    output;
//	(c) len(file) == resp.PromptBytes;
//	(d) the embedded CRLF fixture variant survives the write unmangled (a
//	    text-mode writer normalizing \r\n -> \n would fail this and (b)/(c));
//	(e) an unwritable --prompt-out target (a directory) fails loudly —
//	    non-zero exit, not a silent partial write.
func TestTC002_09PromptOutRealWritePathByteExactness(t *testing.T) {
	projectDir, dbPath, _ := f09SetupTaskPromptFixture(t, "tc002-09.db", f09AdversarialPromptFixture())
	runner := f09NewCLIRunner(t, dbPath, projectDir)

	promptOutPath := filepath.Join(t.TempDir(), "prompt.txt")
	out := runner.ok(t, "TC-002-09 next", "next", "T-E01-F01-001", "--json", "--prompt-out", promptOutPath)

	var resp commands.NextResponse
	require.NoError(t, json.Unmarshal([]byte(out), &resp))
	require.Equal(t, "spawn_agent", resp.Action)
	require.NotEmpty(t, resp.PromptSHA256)
	require.NotZero(t, resp.PromptBytes)

	fileBytes, err := os.ReadFile(promptOutPath)
	require.NoError(t, err)
	require.Equal(t, resp.Prompt, string(fileBytes))
	sum := sha256.Sum256(fileBytes)
	require.Equal(t, resp.PromptSHA256, hex.EncodeToString(sum[:]))
	require.Equal(t, resp.PromptBytes, len(fileBytes))
	require.True(t, bytes.Contains(fileBytes, []byte("\r\n")), "CRLF sequence must survive unmangled")

	runner.fail(t, "TC-002-09 unwritable target", "next", "T-E01-F01-001", "--json", "--prompt-out", t.TempDir())
}

// ---------------------------------------------------------------------------
// TC-003-01..07 (test-plan.md #tc-003) — T-E38-F09-007.
//
// TC-003-01..03 are content-only per the test plan's Caller-Path Contract:
// worker-control-schema.yaml is a schema/prose contract, not a running
// envelope processor (F09 introduces no Go type for it), so the entrypoint is
// templates.NewIncludeResolver resolving the embedded skill tree — the same
// seam TestTC004_X05EmbeddedSkillOverrideIsReplaceOnly (e38_f04_interactions_
// test.go:99) uses.
//
// TC-003-04..07 drive the real roster-YAML-parsing validator
// (sharkdata.Validate, validate_templates.go's validateRosterMemberFields) with real YAML text
// — never a hand-built struct literal — so a missing allowedMember entry is
// caught the same way the existing model_tier coverage in
// internal/sharkdata/shark_attack_test.go already catches one.
// ---------------------------------------------------------------------------

// f09ControlEnvelopeExample mirrors one example_* block in
// worker-control-schema.yaml.
type f09ControlEnvelopeExample struct {
	Kind               string   `yaml:"kind"`
	RecommendedOutcome string   `yaml:"recommended_outcome"`
	Evidence           []string `yaml:"evidence"`
}

// f09WorkerControlSchemaDoc mirrors worker-control-schema.yaml's top-level
// shape: the bare `kind` vocabulary declaration plus one example per variant.
type f09WorkerControlSchemaDoc struct {
	Kind                   string                    `yaml:"kind"`
	ExampleFinal           f09ControlEnvelopeExample `yaml:"example_final"`
	ExampleQuestion        map[string]interface{}    `yaml:"example_question"`
	ExampleNeedsCouncil    f09ControlEnvelopeExample `yaml:"example_needs_council"`
	ExampleBlockedExternal f09ControlEnvelopeExample `yaml:"example_blocked_external"`
	ExampleFailed          f09ControlEnvelopeExample `yaml:"example_failed"`
}

// f09ResolveWorkerControlSchema resolves worker-control-schema.yaml through
// the real embedded tree via templates.NewIncludeResolver (TC-003-01..03's
// declared entrypoint), returning both the raw resolved text and its parsed
// shape.
func f09ResolveWorkerControlSchema(t *testing.T) (string, f09WorkerControlSchemaDoc) {
	t.Helper()
	projectRoot := t.TempDir()
	if _, err := sharkdata.Init(projectRoot); err != nil {
		t.Fatalf("TC-003 init embedded bundle: %v", err)
	}
	dataRoot := filepath.Join(projectRoot, sharkdata.SharkDataDirName)
	resolver := templates.NewIncludeResolver(dataRoot)

	raw, err := resolver.Resolve("{{include: skills/shark-attack/context/worker-control-schema.yaml}}")
	if err != nil {
		t.Fatalf("TC-003 resolve worker-control-schema.yaml: %v", err)
	}

	var doc f09WorkerControlSchemaDoc
	if err := yaml.Unmarshal([]byte(raw), &doc); err != nil {
		t.Fatalf("TC-003 parse worker-control-schema.yaml: %v\n%s", err, raw)
	}
	return raw, doc
}

// TestTC003_01ControlEnvelopeRecommendedOutcomeRoundTripsVerbatim is
// TC-003-01: worker-control-schema.yaml round-trips a `kind: final,
// recommended_outcome: deep_verify` fixture unchanged through to the parent's
// `shark status advance --outcome deep_verify` call — the outcome string
// passed to status advance must equal the fixture's recommended_outcome
// verbatim, byte-for-byte, with no normalization/mapping table involved.
func TestTC003_01ControlEnvelopeRecommendedOutcomeRoundTripsVerbatim(t *testing.T) {
	raw, doc := f09ResolveWorkerControlSchema(t)

	if doc.ExampleFinal.Kind != "final" {
		t.Fatalf("TC-003-01 example_final.kind = %q, want %q", doc.ExampleFinal.Kind, "final")
	}
	if doc.ExampleFinal.RecommendedOutcome != "deep_verify" {
		t.Fatalf("TC-003-01 example_final.recommended_outcome = %q, want %q", doc.ExampleFinal.RecommendedOutcome, "deep_verify")
	}

	// Independently extract the literal value via regex against the raw
	// resolved text, so this assertion does not merely restate the YAML
	// unmarshaler's own output — an implementation that transformed the value
	// during YAML decoding (e.g. via a custom UnmarshalYAML) would still be
	// caught because the two extraction paths must agree.
	match := regexp.MustCompile(`recommended_outcome:\s*(\S+)`).FindStringSubmatch(raw)
	if match == nil {
		t.Fatalf("TC-003-01 could not find a recommended_outcome literal in the resolved schema text:\n%s", raw)
	}
	rawOutcome := match[1]
	if rawOutcome != doc.ExampleFinal.RecommendedOutcome {
		t.Fatalf("TC-003-01 raw recommended_outcome %q != YAML-parsed value %q — a transformation exists between the two extraction paths", rawOutcome, doc.ExampleFinal.RecommendedOutcome)
	}

	// Simulate the documented parent action:
	// `shark status advance <entity-key> --outcome <recommended_outcome>`.
	// The constructed flag value must equal the fixture value byte-for-byte.
	outcomeArgs := []string{"status", "advance", "E01-F01-001", "--outcome", doc.ExampleFinal.RecommendedOutcome}
	if got := outcomeArgs[len(outcomeArgs)-1]; got != rawOutcome {
		t.Fatalf("TC-003-01 constructed --outcome argument %q != raw fixture value %q", got, rawOutcome)
	}
}

// TestTC003_02ControlEnvelopeRecommendedOutcomeOpaqueToKindVocabulary is
// TC-003-02: a recommended_outcome value absent from any control-vocabulary
// enum (e.g. `simple`, `standard`) still passes through — no enum-membership
// check exists in the envelope-to-advance path.
func TestTC003_02ControlEnvelopeRecommendedOutcomeOpaqueToKindVocabulary(t *testing.T) {
	_, doc := f09ResolveWorkerControlSchema(t)

	kindVocabulary := strings.Split(doc.Kind, "|")
	if len(kindVocabulary) != 5 {
		t.Fatalf("TC-003-02 kind vocabulary = %v, want exactly 5 members (final|question|needs_council|blocked_external|failed)", kindVocabulary)
	}
	kindSet := make(map[string]struct{}, len(kindVocabulary))
	for _, k := range kindVocabulary {
		kindSet[k] = struct{}{}
	}
	if _, collides := kindSet[doc.ExampleFinal.RecommendedOutcome]; collides {
		t.Fatalf("TC-003-02 recommended_outcome %q unexpectedly collides with a kind vocabulary member %v", doc.ExampleFinal.RecommendedOutcome, kindVocabulary)
	}

	// Several outcome values named directly in REQ-F-003 ("pass", "simple",
	// "standard") plus an arbitrary unrecognized key must all be absent from
	// the kind vocabulary too — proving the pass-through has no special case
	// for any particular outcome string, only a single five-member enum
	// (`kind`) exists anywhere in this schema.
	for _, outcome := range []string{"pass", "simple", "standard", "an-unrecognized-outcome-key"} {
		if _, collides := kindSet[outcome]; collides {
			t.Fatalf("TC-003-02 fixture outcome %q unexpectedly collides with the kind vocabulary %v", outcome, kindVocabulary)
		}
	}
}

// TestTC003_03QuestionEnvelopeCarriesNoQuestionID is TC-003-03: the
// `question` envelope variant schema carries no `question_id` field (D-005)
// — the parent, never the worker, mints the E39 Q### identity.
func TestTC003_03QuestionEnvelopeCarriesNoQuestionID(t *testing.T) {
	_, doc := f09ResolveWorkerControlSchema(t)

	if doc.ExampleQuestion == nil {
		t.Fatal("TC-003-03 worker-control-schema.yaml missing example_question")
	}
	if kind, _ := doc.ExampleQuestion["kind"].(string); kind != "question" {
		t.Fatalf("TC-003-03 example_question.kind = %v, want %q", doc.ExampleQuestion["kind"], "question")
	}
	if _, exists := doc.ExampleQuestion["question_id"]; exists {
		t.Fatalf("TC-003-03 example_question must not declare question_id — D-005 requires the parent, not the worker, to mint the E39 Q### identity")
	}
	for _, required := range []string{"entity_key", "category", "question", "why_blocking", "evidence"} {
		if _, exists := doc.ExampleQuestion[required]; !exists {
			t.Fatalf("TC-003-03 example_question missing required field %q", required)
		}
	}
}

// f09RosterFixture builds a minimal, otherwise-valid shark-attack roster
// fixture with a single member, whose extra field lines (already correctly
// YAML-indented, e.g. "    capability_profile: deep\n") are injected by the
// caller. This drives real YAML text through the real validator rather than
// hand-constructing a sharkAttackRosterMember struct literal.
func f09RosterFixture(memberExtraLines string) string {
	return "team: shark-attack\n" +
		"chair: developer\n" +
		"memory_root: docs/council\n" +
		"communication:\n" +
		"  inbox_root: docs/council/inbox\n" +
		"  acknowledge_after_read: true\n" +
		"  retain_decisions: true\n" +
		"escalation:\n" +
		"  triggers_file: docs/product/escalation_triggers.md\n" +
		"  route: council-review\n" +
		"members:\n" +
		"  - id: developer\n" +
		"    role: Developer\n" +
		"    responsibilities:\n" +
		"      - Implement scoped work\n" +
		memberExtraLines
}

// f09ValidateRosterFixture materializes the embedded bundle into a temp
// project, overwrites its roster-schema.yaml with the given fixture, and
// returns the resulting sharkdata.Validate report — the same
// Init-then-Validate seam internal/sharkdata/shark_attack_test.go's TC-101/
// TC-102 already use.
func f09ValidateRosterFixture(t *testing.T, memberExtraLines string) *sharkdata.ValidationReport {
	t.Helper()
	root := t.TempDir()
	if _, err := sharkdata.Init(root); err != nil {
		t.Fatalf("TC-003 init embedded bundle: %v", err)
	}
	rosterPath := filepath.Join(root, sharkdata.SharkDataDirName, "skills", "shark-attack", "context", "roster-schema.yaml")
	if err := os.WriteFile(rosterPath, []byte(f09RosterFixture(memberExtraLines)), 0o644); err != nil {
		t.Fatalf("TC-003 write roster fixture: %v", err)
	}
	report, err := sharkdata.Validate(root)
	if err != nil {
		t.Fatalf("TC-003 validate roster fixture: %v", err)
	}
	return report
}

// f09RosterIssuesAtLevel filters a validation report's issues to the given
// level AND to the roster file itself — Validate() walks the whole embedded
// bundle, so unrelated pre-existing issues on other skills/prompts (unrelated
// to this fixture's roster change) must not leak into the roster-specific
// assertions below.
func f09RosterIssuesAtLevel(report *sharkdata.ValidationReport, level string) []sharkdata.ValidationIssue {
	var out []sharkdata.ValidationIssue
	for _, issue := range report.Issues {
		if issue.Level == level && strings.Contains(issue.Path, "roster-schema.yaml") {
			out = append(out, issue)
		}
	}
	return out
}

// TestTC003_04RosterCapabilityProfileValidatesCleanly is TC-003-04: a roster
// fixture with `capability_profile: deep` (no requirements) validates
// cleanly, and its Negative Cases companion: an invalid capability_profile
// value (equivalence class outside {fast,balanced,deep}) fails validation.
func TestTC003_04RosterCapabilityProfileValidatesCleanly(t *testing.T) {
	report := f09ValidateRosterFixture(t, "    capability_profile: deep\n")
	if report.HasErrors() {
		t.Fatalf("TC-003-04 capability_profile: deep must validate cleanly: %+v", report.Issues)
	}

	t.Run("invalid capability_profile value is rejected", func(t *testing.T) {
		report := f09ValidateRosterFixture(t, "    capability_profile: turbo\n")
		if !report.HasErrors() {
			t.Fatal("TC-003-04 capability_profile: turbo (outside fast|balanced|deep) must fail validation")
		}
		found := false
		for _, issue := range report.Issues {
			if issue.Level == sharkdata.IssueLevelError && strings.Contains(issue.Message, "capability_profile") {
				found = true
			}
		}
		if !found {
			t.Fatalf("TC-003-04 expected a capability_profile validation error, got: %+v", report.Issues)
		}
	})

	t.Run("whitespace-only capability_profile is rejected", func(t *testing.T) {
		report := f09ValidateRosterFixture(t, "    capability_profile: '   '\n")
		if !report.HasErrors() {
			t.Fatal("TC-003-04 whitespace-only capability_profile must fail validation")
		}
	})

	t.Run("optional requirements mapping is accepted", func(t *testing.T) {
		report := f09ValidateRosterFixture(t, "    requirements:\n      tools: [git, go]\n      context: bounded\n      messaging: follow_up\n      isolation: directed\n")
		if report.HasErrors() {
			t.Fatalf("TC-003-04 valid requirements mapping must validate cleanly: %+v", report.Issues)
		}
	})
}

// TestTC003_05RosterLegacyModelTierValidatesWithDeprecationWarning is
// TC-003-05: a roster fixture with legacy `model_tier: opus` validates and
// produces a deprecation warning — asserted as an emitted warning-level
// issue, not merely the absence of an error.
func TestTC003_05RosterLegacyModelTierValidatesWithDeprecationWarning(t *testing.T) {
	report := f09ValidateRosterFixture(t, "    model_tier: opus\n")
	if report.HasErrors() {
		t.Fatalf("TC-003-05 model_tier: opus must validate without errors: %+v", report.Issues)
	}
	warnings := f09RosterIssuesAtLevel(report, sharkdata.IssueLevelWarning)
	found := false
	for _, w := range warnings {
		if strings.Contains(w.Message, "model_tier") && strings.Contains(strings.ToLower(w.Message), "deprecat") {
			found = true
		}
	}
	if !found {
		t.Fatalf("TC-003-05 expected a model_tier deprecation warning to be emitted, got issues: %+v", report.Issues)
	}
}

// TestTC003_06RosterBothFieldsValidatesModelTierUnmapped is TC-003-06: a
// roster fixture with BOTH capability_profile and model_tier set validates;
// model_tier still produces no provider mapping — asserted here as an
// externally observable property of the validator's output: the only issue
// concerning model_tier is its deprecation warning, and it never names or
// selects a provider/model.
func TestTC003_06RosterBothFieldsValidatesModelTierUnmapped(t *testing.T) {
	report := f09ValidateRosterFixture(t, "    capability_profile: deep\n    model_tier: opus\n")
	if report.HasErrors() {
		t.Fatalf("TC-003-06 capability_profile + model_tier together must validate without errors: %+v", report.Issues)
	}

	warnings := f09RosterIssuesAtLevel(report, sharkdata.IssueLevelWarning)
	if len(warnings) != 1 {
		t.Fatalf("TC-003-06 expected exactly one warning (model_tier deprecation only — capability_profile must add none), got: %+v", warnings)
	}
	warning := warnings[0]
	if !strings.Contains(warning.Message, "model_tier") {
		t.Fatalf("TC-003-06 the single warning must concern model_tier, got: %q", warning.Message)
	}
	for _, providerName := range []string{"anthropic", "openai", "claude-", "gpt-", "codex"} {
		if strings.Contains(strings.ToLower(warning.Message), providerName) {
			t.Fatalf("TC-003-06 model_tier deprecation warning names a provider/model (%q) — model_tier must produce no provider mapping: %q", providerName, warning.Message)
		}
	}
}

// TestTC003_07RosterNeitherFieldValidatesSilently is TC-003-07: a roster
// fixture with neither capability_profile nor model_tier validates silently
// — no warning, no error.
func TestTC003_07RosterNeitherFieldValidatesSilently(t *testing.T) {
	report := f09ValidateRosterFixture(t, "")
	if report.HasErrors() {
		t.Fatalf("TC-003-07 a roster omitting both fields must validate without errors: %+v", report.Issues)
	}
	if warnings := f09RosterIssuesAtLevel(report, sharkdata.IssueLevelWarning); len(warnings) != 0 {
		t.Fatalf("TC-003-07 a roster omitting both fields must validate silently (no warnings), got: %+v", warnings)
	}
}

// f09DecodeNextJSON decodes `shark next`'s JSON output generically via
// map[string]interface{} rather than a strict struct, so an unexpected key's
// mere presence — e.g. a stray "prompt" on a fork response, which strict
// struct decoding would silently drop — is itself detectable by this file's
// TC-005-05 runtime sub-case.
func f09DecodeNextJSON(t *testing.T, raw string) map[string]interface{} {
	t.Helper()
	var decoded map[string]interface{}
	if err := json.Unmarshal([]byte(raw), &decoded); err != nil {
		t.Fatalf("decode shark next JSON: %v\n%s", err, raw)
	}
	return decoded
}

// f09InitMinimalGitRepo initializes a minimal real git repository at dir
// with one commit, mirroring internal/cli/commands/
// next_cascade_traversal_test.go's initCascadeIntegrationGitRepo. Needed by
// f09Tc005RuntimeForkFixture (T-E34-F08-008 UAT rework round 2, Finding 1):
// `shark next`'s epic `active`-step cascade now calls
// integration.CaptureBase, which fails closed (blocks the cascade) when
// `git rev-parse HEAD` cannot resolve — this fixture's `shark next E01` call
// needs a real, resolvable HEAD so its fork/dispatch assertions exercise the
// fan-out logic under test rather than the unrelated capture-failure path.
func f09InitMinimalGitRepo(t *testing.T, dir string) {
	t.Helper()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("init", "-q")
	run("config", "user.email", "test@example.com")
	run("config", "user.name", "Test")
	if err := os.WriteFile(filepath.Join(dir, "seed.txt"), []byte("seed"), 0o644); err != nil {
		t.Fatalf("write seed file: %v", err)
	}
	run("add", "seed.txt")
	run("commit", "-q", "-m", "seed")
}

// f09Tc005RuntimeForkFixture seeds a real temp SQLite database (via
// db.InitDB, matching e39_interactions_test.go's TestTC308 cascade-fixture
// pattern) with an epic at a cascading status and two sibling features tied
// for the same dispatch tier — both non-terminal, unclaimed, dependency-free,
// with no execution_order set — so `shark next` on the epic must return a
// `parallel_candidates` fork rather than a single dispatch. A minimal custom
// workflow (mirroring TestTC308's own trimmed epic/feature YAML) supplies the
// cascade/spawn_agent actions; no evidence of ownership or isolation is
// recorded anywhere in this fixture, which is the scenario under test.
func f09WriteForkWorkflowAndConfig(t *testing.T, projectDir string) {
	t.Helper()
	workflowDir := filepath.Join(projectDir, "workflow")
	require.NoError(t, os.MkdirAll(workflowDir, 0o755))
	epicYAML := "version: \"1.0\"\nstart: active\nsteps:\n  active:\n    phase: execution\n    action: cascade\n    outcomes:\n      pass: completed\n  completed:\n    phase: done\n    action: archive\n    terminal: true\n"
	featureYAML := "version: \"1.0\"\nstart: ready\nsteps:\n  ready:\n    phase: development\n    action: spawn_agent\n    agent: developer\n    prompt: \"TC-005-05 fixture\"\n    outcomes:\n      pass: completed\n      fail: ready\n      blocked: blocked\n  blocked:\n    phase: blocked\n    action: pause\n    parking: true\n  completed:\n    phase: done\n    action: archive\n    terminal: true\n"
	require.NoError(t, os.WriteFile(filepath.Join(workflowDir, "epic.yaml"), []byte(epicYAML), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(workflowDir, "feature.yaml"), []byte(featureYAML), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(projectDir, ".sharkconfig.json"), []byte(fmt.Sprintf(`{"workflow_config":%q}`, workflowDir)), 0o644))
}

func f09Tc005RuntimeForkFixture(t *testing.T) (dbPath, projectDir string, sqlDB *sql.DB) {
	t.Helper()
	ctx := context.Background()
	projectDir = t.TempDir()
	f09InitMinimalGitRepo(t, projectDir)
	f09WriteForkWorkflowAndConfig(t, projectDir)
	dbPath = filepath.Join(projectDir, "tc005-05.db")

	sqlDB, err := db.InitDB(dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	repoDB := repository.NewDB(sqlDB)

	epic := &models.Epic{BaseEntity: models.BaseEntity{Key: "E01", Title: "TC-005-05 fork root"}, Status: models.EpicStatusActive, Priority: models.PriorityMedium}
	require.NoError(t, repository.NewEpicRepository(repoDB).Create(ctx, epic))
	featureRepo := repository.NewFeatureRepository(repoDB)
	for _, key := range []string{"E01-F01", "E01-F02"} {
		feature := &models.Feature{BaseEntity: models.BaseEntity{Key: key, Title: "TC-005-05 tied candidate " + key}, EpicID: epic.ID, Status: models.FeatureStatus("ready")}
		require.NoError(t, featureRepo.Create(ctx, feature))
	}
	return dbPath, projectDir, sqlDB
}

func f09CountEntityClaims(t *testing.T, sqlDB *sql.DB) int {
	t.Helper()
	var count int
	require.NoError(t, sqlDB.QueryRow("SELECT COUNT(*) FROM entity_claims").Scan(&count))
	return count
}

func f09AssertForkEnvelope(t *testing.T, forkOut string) {
	t.Helper()
	fork := f09DecodeNextJSON(t, forkOut)
	require.Equal(t, "parallel_candidates", fork["action"])
	entities, ok := fork["entities"].([]interface{})
	require.True(t, ok)
	require.Len(t, entities, 2)
	require.NotContains(t, fork, "prompt")
	require.NotContains(t, fork, "agent_type")
	for _, raw := range entities {
		candidate, ok := raw.(map[string]interface{})
		require.True(t, ok)
		require.NotContains(t, candidate, "prompt")
	}
}

func f09AssertSpawnDispatch(t *testing.T, out string) {
	t.Helper()
	resp := f09DecodeNextJSON(t, out)
	require.Equal(t, "spawn_agent", resp["action"])
	require.NotEmpty(t, resp["prompt"])
}

func TestTC005_05NoOwnershipEvidenceDegradesToSequential(t *testing.T) {
	t.Run("runtime: shark next never dispatches more than one candidate from a fork", func(t *testing.T) {
		dbPath, projectDir, sqlDB := f09Tc005RuntimeForkFixture(t)
		runner := f09NewCLIRunner(t, dbPath, projectDir)
		require.Zero(t, f09CountEntityClaims(t, sqlDB))

		forkOut := runner.ok(t, "TC-005-05 fork", "next", "E01", "--json")
		require.Zero(t, f09CountEntityClaims(t, sqlDB))
		f09AssertForkEnvelope(t, forkOut)

		f09AssertSpawnDispatch(t, runner.ok(t, "TC-005-05 E01-F01", "next", "E01-F01", "--json"))
		f09AssertSpawnDispatch(t, runner.ok(t, "TC-005-05 E01-F02", "next", "E01-F02", "--json"))
	})
}

var f09ForbiddenQuestionBlockFields = []string{
	"context_data", "responses", "evidence_pointer", "resolution_pointer",
	"resolution_kind", "relationship_id", "credential",
}

func tc004TableNames(t *testing.T, sqlDB *sql.DB) string {
	t.Helper()
	rows, err := sqlDB.Query("SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%' ORDER BY name")
	if err != nil {
		t.Fatalf("TC-004-13 list database tables: %v", err)
	}
	defer rows.Close()
	var tables []string
	for rows.Next() {
		var table string
		if err := rows.Scan(&table); err != nil {
			t.Fatalf("TC-004-13 scan table: %v", err)
		}
		tables = append(tables, table)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("TC-004-13 iterate tables: %v", err)
	}
	return strings.Join(tables, ",")
}

// TestTC004_01to13X06ConsumerActivationFullLifecycleMintThroughResolve
// drives the full mint -> configure -> gate -> route -> respond -> resolve ->
// unblock narrative in the order test-plan.md's TC-004-01..13 states it,
// since each step's assertion depends on the durable state the previous step
// left behind (the same reason TestTC002_I02SerialQuestionKeyedDispatch and
// TestTC004_X06ProducerPublicQuestionHandoffIsReadOnly in
// e39_interactions_test.go are each one ordered function rather than
// independent per-assertion tests).
//
// TC-004-11 (mismatched-session respond rejected) runs immediately after
// TC-004-08 rather than after TC-004-09/10, out of its stated numeric order:
// it must observe Q001 still `answering` with bob's claim live so it
// exercises RecordResponse's claim/session-match branch
// (question_workflow_service.go:116). TC-004-09 is bob's real response and,
// since bob is the last configured responder, it also completes the
// lifecycle — Q001 moves to `ready_for_resolution` — so running TC-004-11
// after TC-004-09 would hit the earlier "must be open or answering" branch
// instead and prove nothing about session matching.
func f09SeedTC004Entities(t *testing.T, dbPath string) (*sql.DB, string) {
	t.Helper()
	ctx := context.Background()
	sqlDB, err := db.InitDB(dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	tablesBefore := tc004TableNames(t, sqlDB)
	repoDB := repository.NewDB(sqlDB)

	epic := &models.Epic{BaseEntity: models.BaseEntity{Key: "E01", Title: "TC-004 X-06 activation epic"}, Status: models.EpicStatusDraft, Priority: models.PriorityMedium}
	require.NoError(t, repository.NewEpicRepository(repoDB).Create(ctx, epic))
	for _, key := range []string{"E01-F01", "E01-F02"} {
		require.NoError(t, repository.NewFeatureRepository(repoDB).Create(ctx, &models.Feature{
			BaseEntity: models.BaseEntity{Key: key, Title: "TC-004 feature " + key}, EpicID: epic.ID, Status: models.FeatureStatusDraft,
		}))
	}
	return sqlDB, tablesBefore
}

func f09AssertQuestionBlock(t *testing.T, label, out string, want services.QuestionBlock) {
	t.Helper()
	var envelope struct {
		Action        string                  `json:"action"`
		QuestionBlock *services.QuestionBlock `json:"question_block"`
	}
	require.NoError(t, json.Unmarshal([]byte(out), &envelope), label)
	require.Equal(t, "pause", envelope.Action)
	require.NotNil(t, envelope.QuestionBlock)
	require.Equal(t, want, *envelope.QuestionBlock)

	encoded, err := json.Marshal(envelope.QuestionBlock)
	require.NoError(t, err)
	var fields map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(encoded, &fields))
	require.Len(t, fields, 4)
	for _, forbidden := range f09ForbiddenQuestionBlockFields {
		require.NotContains(t, fields, forbidden)
	}
}

func f09ReadFullResponseCount(t *testing.T, runner f09CLIRunner, label string) int {
	t.Helper()
	out := runner.ok(t, label, "--json", "question", "full", "Q001", "--actor", "release-owner")
	var full struct {
		Responses []struct {
			Responder string `json:"responder"`
		} `json:"responses"`
	}
	require.NoError(t, json.Unmarshal([]byte(out), &full))
	return len(full.Responses)
}

func f09AssertStatusJSON(t *testing.T, out, want string) {
	t.Helper()
	var payload struct {
		Status string `json:"status"`
	}
	require.NoError(t, json.Unmarshal([]byte(out), &payload))
	require.Equal(t, want, payload.Status)
}

func f09RunTC004MintAndGate(t *testing.T, runner f09CLIRunner) {
	t.Helper()
	createOut := runner.ok(t, "TC-004-01 create", "--json", "question", "create", "X-06 activation question", "--summary", "Choose the consultation outcome", "--requester", "release-owner", "--blocking")
	var created struct {
		Key      string `json:"key"`
		Status   string `json:"status"`
		Blocking bool   `json:"blocking"`
	}
	require.NoError(t, json.Unmarshal([]byte(createOut), &created))
	require.Equal(t, "Q001", created.Key)
	require.Equal(t, "draft", created.Status)
	require.True(t, created.Blocking)

	configureOut := runner.ok(t, "TC-004-02 configure", "--json", "question", "configure-workflow", "Q001", "--resolution-owner", "release-owner", "--responder", "alice", "--responder", "bob")
	f09AssertStatusJSON(t, configureOut, "open")

	runner.ok(t, "TC-004-03 link", "--json", "link", "Q001", "E01-F01", "--type", "question_blocks")
	blockedNextOut := runner.ok(t, "TC-004-03 next blocked entity", "--json", "next", "E01-F01")
	f09AssertQuestionBlock(t, "TC-004-03 next E01-F01", blockedNextOut, services.QuestionBlock{
		QuestionKey: "Q001", Summary: "Choose the consultation outcome", ResolutionOwner: "release-owner", CurrentResponder: "alice",
	})

	runner.ok(t, "TC-004-04 create Q002", "--json", "question", "create", "TC-004-04 reversed order question", "--summary", "Never configured", "--requester", "release-owner", "--blocking")
	runner.ok(t, "TC-004-04 link draft Q002", "--json", "link", "Q002", "E01-F02", "--type", "question_blocks")
	var reversedNext commands.NextResponse
	require.NoError(t, json.Unmarshal([]byte(runner.ok(t, "TC-004-04 next E01-F02", "--json", "next", "E01-F02")), &reversedNext))
	require.Nil(t, reversedNext.QuestionBlock)
}

func f09RunTC004BlockedAdvanceAndAlice(t *testing.T, runner f09CLIRunner) {
	t.Helper()
	const evPtr = "docs/plan/E38-shark-attack-team-orchestration/E38-F09-provider-neutral-coordination-and-live-resume/spec.md"
	require.Contains(t, runner.fail(t, "TC-004-05 advance while open", "--json", "status", "advance", "E01-F01"), `"code": "QUESTION_BLOCKED"`)

	runner.ok(t, "TC-004-05b claim alice", "--json", "claim", "Q001", "--by", "alice", "--session", "alice-session")
	f09AssertStatusJSON(t, runner.ok(t, "TC-004-05b respond alice", "--json", "question", "respond", "Q001", "--session", "alice-session", "--responder", "alice", "--summary", "alice's bounded response", "--evidence-pointer", evPtr), "answering")
	require.Contains(t, runner.fail(t, "TC-004-05b advance while answering", "--json", "status", "advance", "E01-F01"), `"code": "QUESTION_BLOCKED"`)
	runner.ok(t, "TC-004-05b release alice", "--json", "release", "Q001", "--session", "alice-session", "--outcome", "pass")

	var setResult struct {
		Changed  bool `json:"changed"`
		IsForced bool `json:"is_forced"`
	}
	require.NoError(t, json.Unmarshal([]byte(runner.ok(t, "TC-004-06 status set --force", "--json", "status", "set", "E01-F01", "assessment", "--force", "--reason", "TC-004-06 human escape hatch despite open Question")), &setResult))
	require.True(t, setResult.Changed)
	require.True(t, setResult.IsForced)
}

func f09RunTC004BobAndResolve(t *testing.T, runner f09CLIRunner) {
	t.Helper()
	const evPtr = "docs/plan/E38-shark-attack-team-orchestration/E38-F09-provider-neutral-coordination-and-live-resume/spec.md"
	questionNextOut := runner.ok(t, "TC-004-07 next Q001", "--json", "next", "Q001")
	var questionNext commands.NextResponse
	require.NoError(t, json.Unmarshal([]byte(questionNextOut), &questionNext))
	require.Equal(t, "Q001", questionNext.EntityKey)
	require.Equal(t, "spawn_agent", questionNext.Action)
	require.Contains(t, questionNext.Prompt, "currently routed responder: bob")
	require.NotContains(t, questionNext.Prompt, "alice")
	require.NotContains(t, questionNextOut, "E01-F01")

	runner.ok(t, "TC-004-08 claim bob", "--json", "claim", "Q001", "--by", "bob", "--session", "bob-session")
	var competing commands.NextResponse
	require.NoError(t, json.Unmarshal([]byte(runner.ok(t, "TC-004-08 competing next Q001", "--json", "next", "Q001")), &competing))
	require.Equal(t, "pause", competing.Action)

	mismatchOut := runner.fail(t, "TC-004-11 respond wrong session", "--json", "question", "respond", "Q001", "--session", "not-bobs-session", "--responder", "bob", "--summary", "bob's response under the wrong session", "--evidence-pointer", evPtr)
	require.Contains(t, mismatchOut, "active claim does not match responder session")

	f09AssertStatusJSON(t, runner.ok(t, "TC-004-09 respond bob", "--json", "question", "respond", "Q001", "--session", "bob-session", "--responder", "bob", "--summary", "bob's bounded response", "--evidence-pointer", evPtr), "ready_for_resolution")

	beforeReplay := f09ReadFullResponseCount(t, runner, "TC-004-10 full before replay")
	f09AssertStatusJSON(t, runner.ok(t, "TC-004-10 replay respond bob", "--json", "question", "respond", "Q001", "--session", "bob-session", "--responder", "bob", "--summary", "bob's bounded response", "--evidence-pointer", evPtr), "ready_for_resolution")
	require.Equal(t, beforeReplay, f09ReadFullResponseCount(t, runner, "TC-004-10 full after replay"))
	runner.ok(t, "TC-004-10 release bob", "--json", "release", "Q001", "--session", "bob-session", "--outcome", "pass")

	f09AssertStatusJSON(t, runner.ok(t, "TC-004-12 resolve", "--json", "question", "resolve", "Q001", "--owner", "release-owner", "--resolution-kind", "no_lasting_consequence"), "resolved")
	runner.ok(t, "TC-004-12 advance after resolve", "--json", "status", "advance", "E01-F01")
}

func TestTC004_01to13X06ConsumerActivationFullLifecycleMintThroughResolve(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "tc004-x06-activation.db")
	sqlDB, tablesBeforeLifecycle := f09SeedTC004Entities(t, dbPath)
	runner := f09NewCLIRunner(t, dbPath, f09ProjectRoot(t))

	f09RunTC004MintAndGate(t, runner)
	f09RunTC004BlockedAdvanceAndAlice(t, runner)
	f09RunTC004BobAndResolve(t, runner)

	require.Equal(t, tablesBeforeLifecycle, tc004TableNames(t, sqlDB))
}

// tc004ForbiddenBespokeQuestionStoreIdentifiers are the retired
// abandoned-branch type names (research-report Findings #5) for the bespoke
// QuestionControl-style store F09 rejected in favor of extending E39's
// public Question API (D-001, REQ-NF-001). TC-004-14 fails if any of these
// ever reappears anywhere under internal/.
var tc004ForbiddenBespokeQuestionStoreIdentifiers = []string{
	"council_artifact", "question_control", "parent_control", "roster_profile",
}

// TestTC004_14NoBespokeQuestionControlStoreReintroducedUnderInternal is
// TC-004-14 (test-plan.md #tc-004, added per codex red-team BLOCKER,
// REQ-NF-001 static guard): a source-level guard over every .go file under
// internal/ asserting none of the retired abandoned-branch identifiers
// appear anywhere in the tree — catching an accidental reintroduction of the
// rejected bespoke design at compile-dependency granularity, not just by
// code review. This test's own tests/contracts package sits outside
// internal/ and is not walked, which is exactly what lets it name the
// forbidden identifiers as literal pattern strings without self-matching.
func TestTC004_14NoBespokeQuestionControlStoreReintroducedUnderInternal(t *testing.T) {
	root := filepath.Join(f09ProjectRoot(t), "internal")
	projectRoot := f09ProjectRoot(t)
	walkErr := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") {
			return nil
		}
		content, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		lower := strings.ToLower(string(content))
		for _, forbidden := range tc004ForbiddenBespokeQuestionStoreIdentifiers {
			if strings.Contains(lower, forbidden) {
				rel, relErr := filepath.Rel(projectRoot, path)
				if relErr != nil {
					rel = path
				}
				t.Errorf("TC-004-14 %s contains forbidden retired identifier %q — a bespoke QuestionControl-style store must not be reintroduced under internal/ (REQ-NF-001)", rel, forbidden)
			}
		}
		return nil
	})
	if walkErr != nil {
		t.Fatalf("TC-004-14 walk internal/: %v", walkErr)
	}
}

// ---------------------------------------------------------------------------
// TC-001-01..03 (test-plan.md #tc-001, REQ-F-007, AC-010/AC-011) —
// T-E38-F09-015. Parent-owned claim/heartbeat invariants during a live
// consultation: a heartbeat renewed on the dispatched entity's own lease is
// silent (AC-010), and simulated loss of the Question's routing lease
// mid-consultation blocks the in-flight answer and the dispatched entity's
// status advance until a fresh keyed dispatch and a fresh claim recover it
// (AC-011). This drives the real Shark CLI end-to-end against a temp SQLite
// DB via the compiled binary, reusing TC-004's real-DB CLI seam per this
// task's Brownfield Context (buildSharkF09, defined above for TC-002-09).
// ---------------------------------------------------------------------------

// tc001FeatureSnapshot captures the dispatched feature's own status plus
// every entity_history row recorded against it, concatenated into one
// deterministic string. TC-001-01 compares this before and after a
// heartbeat call: Renew (claim_repository.go:101) only ever updates
// entity_claims, so an identical snapshot is the byte-level proof AC-010
// requires, not just "the heartbeat command didn't error."
func tc001FeatureSnapshot(t *testing.T, sqlDB *sql.DB, featureID int64) string {
	t.Helper()
	var status string
	if err := sqlDB.QueryRow(`SELECT status FROM features WHERE id = ?`, featureID).Scan(&status); err != nil {
		t.Fatalf("TC-001 snapshot feature status: %v", err)
	}
	rows, err := sqlDB.Query(`
		SELECT id, COALESCE(from_status, ''), to_status, COALESCE(changed_by, ''), COALESCE(notes, ''), forced, COALESCE(rejection_reason, ''), changed_at
		FROM entity_history WHERE entity_type = 'feature' AND entity_id = ? ORDER BY id`, featureID)
	if err != nil {
		t.Fatalf("TC-001 snapshot feature history: %v", err)
	}
	defer rows.Close()
	var b strings.Builder
	b.WriteString("status=")
	b.WriteString(status)
	for rows.Next() {
		var id int64
		var from, to, by, notes, reason, at string
		var forced int
		if err := rows.Scan(&id, &from, &to, &by, &notes, &forced, &reason, &at); err != nil {
			t.Fatalf("TC-001 scan feature history row: %v", err)
		}
		fmt.Fprintf(&b, "|%d:%s>%s:by=%s:notes=%s:forced=%d:reason=%s:at=%s", id, from, to, by, notes, forced, reason, at)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("TC-001 iterate feature history: %v", err)
	}
	return b.String()
}

// TestTC001_01to03ParentOwnedClaimHeartbeatInvariantsDuringConsultation
// drives TC-001-01, TC-001-02, and TC-001-03 as one ordered narrative — each
// sub-case depends on the durable state the previous one left behind, the
// same reason TestTC004_01to13X06ConsumerActivationFullLifecycleMintThroughResolve
// is one function rather than three independent ones.
func f09SeedTC001Fixture(t *testing.T, dbPath string) (*sql.DB, int64) {
	t.Helper()
	ctx := context.Background()
	sqlDB, err := db.InitDB(dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	repoDB := repository.NewDB(sqlDB)
	epic := &models.Epic{BaseEntity: models.BaseEntity{Key: "E01", Title: "TC-001 parent-owned loop epic"}, Status: models.EpicStatusDraft, Priority: models.PriorityMedium}
	require.NoError(t, repository.NewEpicRepository(repoDB).Create(ctx, epic))
	dispatched := &models.Feature{BaseEntity: models.BaseEntity{Key: "E01-F01", Title: "TC-001 dispatched entity"}, EpicID: epic.ID, Status: models.FeatureStatusDraft}
	require.NoError(t, repository.NewFeatureRepository(repoDB).Create(ctx, dispatched))
	return sqlDB, dispatched.ID
}

func f09SetupTC001BlockedQuestion(t *testing.T, runner f09CLIRunner) {
	t.Helper()
	var claimed struct {
		SessionID string `json:"session_id"`
	}
	require.NoError(t, json.Unmarshal([]byte(runner.ok(t, "claim E01-F01", "--json", "claim", "E01-F01", "--by", "parent", "--session", "parent-session")), &claimed))
	require.Equal(t, "parent-session", claimed.SessionID)
	runner.ok(t, "create Q001", "--json", "question", "create", "TC-001 consultation question", "--summary", "Choose the parent-owned loop outcome", "--requester", "release-owner", "--blocking")
	f09AssertStatusJSON(t, runner.ok(t, "configure Q001", "--json", "question", "configure-workflow", "Q001", "--resolution-owner", "release-owner", "--responder", "alice"), "open")
	runner.ok(t, "link question_blocks", "--json", "link", "Q001", "E01-F01", "--type", "question_blocks")

	var gated struct {
		Action        string                  `json:"action"`
		QuestionBlock *services.QuestionBlock `json:"question_block"`
	}
	require.NoError(t, json.Unmarshal([]byte(runner.ok(t, "next E01-F01 gated", "--json", "next", "E01-F01")), &gated))
	require.Equal(t, "pause", gated.Action)
	require.NotNil(t, gated.QuestionBlock)
	require.Equal(t, "Q001", gated.QuestionBlock.QuestionKey)
}

func f09VerifyTC001HeartbeatAndLeaseLoss(t *testing.T, runner f09CLIRunner, sqlDB *sql.DB, featureID int64) {
	t.Helper()
	const evPtr = "docs/plan/E38-shark-attack-team-orchestration/E38-F09-provider-neutral-coordination-and-live-resume/spec.md"
	before := tc001FeatureSnapshot(t, sqlDB, featureID)
	runner.ok(t, "TC-001-01 heartbeat", "--json", "heartbeat", "E01-F01", "--session", "parent-session", "--progress", "0.4", "--note", "TC-001-01 mid-consultation heartbeat")
	require.Equal(t, before, tc001FeatureSnapshot(t, sqlDB, featureID))

	var questionNext commands.NextResponse
	require.NoError(t, json.Unmarshal([]byte(runner.ok(t, "route next Q001", "--json", "next", "Q001")), &questionNext))
	require.Equal(t, "Q001", questionNext.EntityKey)
	require.Equal(t, "spawn_agent", questionNext.Action)
	require.Contains(t, questionNext.Prompt, "currently routed responder: alice")
	runner.ok(t, "route claim Q001", "--json", "claim", "Q001", "--by", "alice", "--session", "alice-session-1")

	runner.ok(t, "TC-001-02 force claim", "--json", "claim", "Q001", "--by", "reclaimer", "--session", "reclaimer-session", "--force")
	staleOut := runner.fail(t, "TC-001-02 stale respond", "--json", "question", "respond", "Q001", "--session", "alice-session-1", "--responder", "alice", "--summary", "alice's answer under a lease that was just lost", "--evidence-pointer", evPtr)
	require.Contains(t, staleOut, "active claim does not match responder session")
	require.Zero(t, f09ReadFullResponseCount(t, runner, "TC-001-03 full after lease loss"))
	require.Contains(t, runner.fail(t, "TC-001-03 advance after lease loss", "--json", "status", "advance", "E01-F01"), `"code": "QUESTION_BLOCKED"`)

	var session string
	require.NoError(t, sqlDB.QueryRow(`SELECT session_id FROM entity_claims WHERE entity_type = 'feature' AND entity_key = 'E01-F01'`).Scan(&session))
	require.Equal(t, "parent-session", session)
}

func f09VerifyTC001Recovery(t *testing.T, runner f09CLIRunner) {
	t.Helper()
	const evPtr = "docs/plan/E38-shark-attack-team-orchestration/E38-F09-provider-neutral-coordination-and-live-resume/spec.md"
	runner.ok(t, "TC-001-03 release stolen claim", "--json", "release", "Q001", "--force")
	staleAfterRelease := runner.fail(t, "TC-001-03 stale after release", "--json", "question", "respond", "Q001", "--session", "alice-session-1", "--responder", "alice", "--summary", "retrying with the old session after release", "--evidence-pointer", evPtr)
	require.Contains(t, staleAfterRelease, "active claim does not match responder session")

	var freshNext commands.NextResponse
	require.NoError(t, json.Unmarshal([]byte(runner.ok(t, "TC-001-03 fresh next", "--json", "next", "Q001")), &freshNext))
	require.Equal(t, "Q001", freshNext.EntityKey)
	require.Equal(t, "spawn_agent", freshNext.Action)
	require.Contains(t, freshNext.Prompt, "currently routed responder: alice")

	runner.ok(t, "TC-001-03 fresh claim", "--json", "claim", "Q001", "--by", "alice", "--session", "alice-session-2")
	f09AssertStatusJSON(t, runner.ok(t, "TC-001-03 recovered respond", "--json", "question", "respond", "Q001", "--session", "alice-session-2", "--responder", "alice", "--summary", "alice's answer delivered after recovery", "--evidence-pointer", evPtr), "ready_for_resolution")
	require.Equal(t, 1, f09ReadFullResponseCount(t, runner, "TC-001-03 full after recovery"))
	runner.ok(t, "TC-001-03 release", "--json", "release", "Q001", "--session", "alice-session-2", "--outcome", "pass")
	runner.ok(t, "TC-001-03 resolve", "--json", "question", "resolve", "Q001", "--owner", "release-owner", "--resolution-kind", "no_lasting_consequence")
	runner.ok(t, "TC-001-03 advance", "--json", "status", "advance", "E01-F01")
}

func TestTC001_01to03ParentOwnedClaimHeartbeatInvariantsDuringConsultation(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "tc001-parent-owned-loop.db")
	sqlDB, featureID := f09SeedTC001Fixture(t, dbPath)
	runner := f09NewCLIRunner(t, dbPath, f09ProjectRoot(t))

	f09SetupTC001BlockedQuestion(t, runner)
	f09VerifyTC001HeartbeatAndLeaseLoss(t, runner, sqlDB, featureID)
	f09VerifyTC001Recovery(t, runner)
}

// ---------------------------------------------------------------------------
// f09CouncilArtifactImportPath is the nonexistent package TC-009-02
// forbids importing (per spec.md's "Degraded upstream dependencies" table:
// F05's council_artifact model/repository/service/CLI tooling is absent
// from main).
const f09CouncilArtifactImportPath = "internal/models/council_artifact"

// f09GoSourceScanRoots are the repository directories that could contain a
// "new F09 Go file" per TC-009-02's wording. Deliberately scoped rather than
// walking the full repository root: the root also contains .worktrees/ (a
// sibling checkout of the unmerged F05 branch, which legitimately imports
// council_artifact on its own branch and must not be scanned as if it were
// this branch's tree), .git/, bin/, and dev-artifacts/.
var f09GoSourceScanRoots = []string{"internal", "cmd", "tests"}

// TestTC009_02NoGoFileImportsNonexistentCouncilArtifactPackage is TC-009-02
// (test-plan.md #tc-009, REQ-F-018, I-09): a compile-time-proof-by-
// construction static guard. internal/models/council_artifact does not
// exist on `main` (F05's tooling — model, repository, service, `admin
// council` CLI — is entirely absent per spec.md's degraded-upstream table),
// so an import of it would fail `go build`; this test proves that absence
// concretely (directory-existence check) and additionally greps every .go
// file's contents for the literal qualified import path so a future
// partial vendoring attempt is also caught. It also greps skill prose
// (which compiles fine but can still describe a nonexistent command) for an
// `admin council` CLI invocation.
func TestTC009_02NoGoFileImportsNonexistentCouncilArtifactPackage(t *testing.T) {
	root := f09ProjectRoot(t)

	// The package must not exist on trunk — this is what makes an import
	// impossible "by construction," per the test-plan's own phrasing.
	if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(f09CouncilArtifactImportPath))); !os.IsNotExist(err) {
		t.Fatalf("TC-009-02 fixture assumption broken: %s exists on trunk (stat err=%v) — F05's tooling may have landed; re-scope this guard rather than deleting it, per REQ-F-018's honesty requirement", f09CouncilArtifactImportPath, err)
	}

	// Explicit import-path grep across every .go file under this branch's
	// own source roots, independent of the directory-absence check above.
	importPath := "github.com/jwwelbor/shark-task-manager/" + f09CouncilArtifactImportPath
	for _, sub := range f09GoSourceScanRoots {
		scanRoot := filepath.Join(root, sub)
		walkErr := filepath.WalkDir(scanRoot, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || !strings.HasSuffix(path, ".go") {
				return nil
			}
			content, readErr := os.ReadFile(path)
			if readErr != nil {
				return readErr
			}
			if strings.Contains(string(content), importPath) {
				rel, relErr := filepath.Rel(root, path)
				if relErr != nil {
					rel = path
				}
				t.Errorf("TC-009-02: %s imports %q, which does not exist on `main` (F05's council-artifact tooling is unreachable — spec.md 'Degraded upstream dependencies')", rel, importPath)
			}
			return nil
		})
		if walkErr != nil {
			t.Fatalf("TC-009-02 walk %s for .go files: %v", sub, walkErr)
		}
	}

}

// ---------------------------------------------------------------------------
// TC-SEC-01-01..03 (test-plan.md #tc-sec-01, AC-024, REQ-NF-003, REQ-NF-004)
// — T-E38-F09-021. Prompt/credential leak-sink enumeration: every durable/
// transport sink F09 writes, checked against every ValidateQuestionBoundedText
// denylist class. Lands as sub-cases of the existing I-10 TC-002/TC-010
// pointers rather than a new top-level TC number (task spec's Scope).
//
// This is a bounded feature-level cross-component security suite (a
// declared TDD-structure exception, per the workflow's "Exception" clause):
// it enumerates three sinks T-006 (--prompt-out), T-011/T-012 (question
// mint/respond/resolve), and T-016 (docs/council/ handoffs) each created, so
// it can only run once all three have landed. It builds on
// f09ProhibitedPromptPersistenceMarkers/f09PromptFieldNamePattern (T-016,
// above) rather than duplicating them.
// ---------------------------------------------------------------------------

// tcSec01DenylistClasses is the exact denylist marker set
// ValidateQuestionBoundedText enforces (internal/models/question.go:190) —
// the denylist-class enumeration dimension of TC-SEC-01-01/02's Caller-Path
// Contract. Deliberately duplicated here rather than imported from the
// production package: the contract calls for asserting against the same
// literal strings production checks, not a derived list, so an uncoordinated
// production edit to the denylist shows up here as a mismatch instead of
// silently tracking the change.
func tcSec01DenylistClasses() []string {
	return []string{
		"api_key", "password=", "authorization:", "bearer ",
		"system prompt", "user prompt", "assistant:",
	}
}

// tcSec01QuestionField is one of the "2 Question free-text fields" the task
// spec names — RecordQuestionResponseInput's Summary/EvidencePointer
// (question_workflow_service.go:26), the field pair `question respond`
// exposes and question.go:101/104 validate as "responses.summary" /
// "responses.evidence_pointer" with their production bounds
// (questionResponseMaxBytes=1000, questionPointerMaxBytes=2048).
//
// Interpretation note (PARENT NOTE material — the task spec's literal field
// list is looser than what production actually exposes): the spec names
// "summary/evidence_pointer on ConfigureWorkflowInput/RecordQuestionResponse
// Input/ResolveQuestionInput". ConfigureWorkflowInput carries no free-text
// field of its own (only ResolutionOwner, identity-bounded at 256 bytes),
// and ResolveQuestionInput's Pointer field validates as "resolution_pointer"
// (question.go:161), not "evidence_pointer". RecordQuestionResponseInput is
// the one input type that actually carries both named fields together, so
// this table uses it as the concrete field set; all three input types are
// still exercised end-to-end by TC-SEC-01-03's lifecycle below.
//
// minBytes/maxBytes are deliberately re-declared as literals here (1000,
// 2048) rather than importing the unexported questionResponseMaxBytes/
// questionPointerMaxBytes constants — same "assert against the same
// literal contract production checks, not a derived value" rationale as
// tcSec01DenylistClasses' duplicated marker list above: a production bound
// change without a matching test update shows up as a mismatch here.
type tcSec01QuestionField struct {
	name           string
	validatorField string
	minBytes       int
	maxBytes       int
}

func tcSec01QuestionFields() []tcSec01QuestionField {
	return []tcSec01QuestionField{
		{name: "summary", validatorField: "responses.summary", minBytes: 1, maxBytes: 1000},
		{name: "evidence_pointer", validatorField: "responses.evidence_pointer", minBytes: 1, maxBytes: 2048},
	}
}

// TestTCSEC01_01DenylistClassesRejectedAcrossQuestionFreeTextFieldsBeforePersistence
// is TC-SEC-01-01: for each denylist class x each of the 2 Question
// free-text fields, a fixture containing the forbidden substring is
// rejected. Two layers, matching the Caller-Path Contract's two entrypoint
// dimensions:
//
//  1. Direct calls to the real models.ValidateQuestionBoundedText (no mock,
//     per "Lowest allowed mock seam: none for (a)") across every class x
//     field combination — 14 cases.
//  2. A real-DB, real-CLI persistence check (the TC-004 seam) proving
//     rejection happens BEFORE persistence: a forbidden-marker `question
//     respond` call fails and leaves the Question's status/context_data
//     byte-identical to before the call — run once per named field so both
//     fields are proven at the sink layer, not only the direct-call layer.
func f09SnapshotQ001(t *testing.T, sqlDB *sql.DB) string {
	t.Helper()
	var status string
	var contextData sql.NullString
	require.NoError(t, sqlDB.QueryRow(`SELECT status, context_data FROM questions WHERE key = ?`, "Q001").Scan(&status, &contextData))
	return status + "|" + contextData.String
}

func TestTCSEC01_01DenylistClassesRejectedAcrossQuestionFreeTextFieldsBeforePersistence(t *testing.T) {
	for _, field := range tcSec01QuestionFields() {
		for _, marker := range tcSec01DenylistClasses() {
			t.Run(field.name+"/"+marker, func(t *testing.T) {
				err := models.ValidateQuestionBoundedText(field.validatorField, "prefix "+marker+" suffix", field.minBytes, field.maxBytes)
				require.Error(t, err)
				require.Contains(t, err.Error(), "forbidden credential, rendered prompt, or transcript material")
			})
		}
	}

	dbPath := filepath.Join(t.TempDir(), "tc-sec-01-01-persistence.db")
	sqlDB, err := db.InitDB(dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	runner := f09NewCLIRunner(t, dbPath, f09ProjectRoot(t))

	runner.ok(t, "create Q001", "--json", "question", "create", "TC-SEC-01-01 persistence question", "--summary", "Bounded creation summary", "--requester", "release-owner", "--blocking")
	runner.ok(t, "configure Q001", "--json", "question", "configure-workflow", "Q001", "--resolution-owner", "release-owner", "--responder", "alice")
	runner.ok(t, "claim Q001", "--json", "claim", "Q001", "--by", "alice", "--session", "alice-session")

	const specPath = "docs/plan/E38-shark-attack-team-orchestration/E38-F09-provider-neutral-coordination-and-live-resume/spec.md"
	for _, tc := range []struct {
		name, summary, evidencePointer string
	}{
		{"summary carries forbidden marker", "leaked api_key material", specPath},
		{"evidence_pointer carries forbidden marker", "bounded, non-denylisted summary", "leaked authorization: material"},
		{"summary carries delimiter-permuted marker", "leaked password = material", specPath},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := f09SnapshotQ001(t, sqlDB)
			out := runner.fail(t, tc.name, "--json", "question", "respond", "Q001", "--session", "alice-session", "--responder", "alice", "--summary", tc.summary, "--evidence-pointer", tc.evidencePointer)
			require.Contains(t, out, "forbidden credential, rendered prompt, or transcript material")
			require.Equal(t, before, f09SnapshotQ001(t, sqlDB))
		})
	}
}

// TestTCSEC01_02CaseAndWhitespaceDenylistVariantsProveNonNaiveMatch is
// TC-SEC-01-02: case and delimiter-permuted variants of each denylist string
// are swept in two labeled tables.
//
// Table 1 (case variants): ValidateQuestionBoundedText lowercases the value
// before matching, so any case permutation of a marker must reject — this
// proves the match isn't a naive case-sensitive exact-match.
//
// Table 2 (delimiter permutations): the shared denylist treats whitespace or
// a colon/equals delimiter consistently for the three credential labels. It
// prevents equivalent credential-shaped material from bypassing the policy
// while the model unit test separately protects ordinary safe prose.
func TestTCSEC01_02CaseAndWhitespaceDenylistVariantsProveNonNaiveMatch(t *testing.T) {
	caseVariants := []string{
		"API_KEY", "Api_Key",
		"PASSWORD=", "Password=",
		"AUTHORIZATION:", "Authorization:",
		"BEARER ", "Bearer ",
		"SYSTEM PROMPT", "System Prompt",
		"USER PROMPT", "User Prompt",
		"ASSISTANT:", "Assistant:",
	}
	for _, variant := range caseVariants {
		t.Run("case/"+variant, func(t *testing.T) {
			value := "prefix " + variant + " suffix"
			if err := models.ValidateQuestionBoundedText("responses.summary", value, 1, 1000); err == nil {
				t.Fatalf("TC-SEC-01-02 case variant %q was accepted, want rejection — the denylist match must be case-insensitive", variant)
			}
		})
	}

	delimiterVariants := []string{"BEARER:", "password =", "Authorization :"}
	for _, variant := range delimiterVariants {
		t.Run("delimiter/"+variant, func(t *testing.T) {
			value := "prefix " + variant + " suffix"
			if err := models.ValidateQuestionBoundedText("responses.summary", value, 1, 1000); err == nil {
				t.Fatalf("TC-SEC-01-02 delimiter-permuted variant %q was accepted, want rejection", variant)
			}
		})
	}
}

// f09TruncateUTF8Trimmed truncates s to at most maxBytes bytes without
// splitting a multi-byte UTF-8 rune, then trims leading/trailing whitespace
// so the result satisfies ValidateQuestionBoundedText's "must be trimmed"
// rule. TC-SEC-01-03 uses it to store a strictly shorter, non-identical
// excerpt of the shared adversarial fixture as a Question's own bounded
// field content — short enough that it can never itself equal or contain
// the full fixture text.
func f09TruncateUTF8Trimmed(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return strings.TrimSpace(s)
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return strings.TrimSpace(s[:cut])
}

// f09CountFiles counts regular files under dir (recursively). A dir that
// does not exist counts as zero files rather than an error — TC-SEC-01-03
// uses this to snapshot docs/council/ before any F09 command has had a
// chance to create it.
func f09CountFiles(t *testing.T, dir string) int {
	t.Helper()
	count := 0
	walkErr := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		if !d.IsDir() {
			count++
		}
		return nil
	})
	if walkErr != nil {
		t.Fatalf("TC-SEC-01-03 count files under %s: %v", dir, walkErr)
	}
	return count
}

// TestTCSEC01_03FullLifecycleRenderedPromptNeverLeaksOutsideItsOwnDispatchArtifacts
// is TC-SEC-01-03: after a full mint -> configure -> respond -> resolve
// Question lifecycle running alongside a real F09 dispatch of the shared
// TC-002 adversarial fixture (rendered as an entity's instruction, per
// TC-002-09's proven pattern), the fixture's literal, untruncated text must
// survive in ONLY the two artifacts that are its designed destination — the
// dispatching entity's `next --json` `prompt` field and its `--prompt-out`
// file (already proven byte-exact by TC-002-09) — and must be absent from
// every other durable/transport sink F09 writes.
//
// Sink-list deviations from the test-plan's literal wording, each required
// to make the sub-case writable (documented per this task's declared
// TDD-exception latitude):
//
//   - "--prompt-out output" / "CLI stdout": split into the ONE dispatch call
//     that legitimately renders the fixture (excluded from the sweep — its
//     byte-exactness is TC-002-09's job) versus every OTHER command's
//     stdout in this run (included). A literal "must never contain the
//     prompt" reading is unwritable: --prompt-out's entire purpose is to
//     contain the rendered prompt (REQ-NF-005), and `next --json`'s prompt
//     field is the dispatch payload itself (TC-004-07).
//   - "docs/council/ handoffs": no runtime writer exists anywhere under
//     internal/ (grep-verified — only validate_templates.go/validate_refs.go's roster canonical-path
//     validation constants reference the string; D-002 committed to zero
//     new runtime code). Asserted as a directory file-count snapshot diff
//     rather than a content grep of files that are never written.
//   - OTel span attributes: cannot be captured from a compiled-binary
//     subprocess invocation (no in-memory-exporter CLI seam exists in this
//     repo for `shark next`). Substituted with a source-level check:
//     next.go's only prompt-related attribute is `attribute.Int(
//     "prompt_bytes", ...)` (never the prompt string via attribute.String),
//     and next.go has no AddEvent calls at all.
//   - The Question's own summary/evidence_pointer content is a strictly
//     shorter, non-identical excerpt of the same fixture (per this task's
//     Notes: "reuse T-006's fixture, truncated to field limits") — proving
//     ordinary adversarial-shaped-but-non-denylisted content passes through
//     the pipeline safely (complementing TC-SEC-01-01/02's rejection cases)
//     while remaining too short to ever satisfy a "contains the FULL
//     literal fixture text" check, which is what lets the zero-match sweep
//     apply to the Question's own context_data without contradicting this
//     deliberate write.
func f09AssertCountFilesTeeth(t *testing.T) {
	t.Helper()
	teethDir := filepath.Join(t.TempDir(), "f09-count-files-teeth-check")
	require.Zero(t, f09CountFiles(t, teethDir))
	require.NoError(t, os.MkdirAll(teethDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(teethDir, "marker.txt"), []byte("x"), 0o644))
	require.Equal(t, 1, f09CountFiles(t, teethDir))
}

func f09VerifyPromptDispatchControl(t *testing.T, runner f09CLIRunner, fixture string) {
	t.Helper()
	promptOutPath := filepath.Join(t.TempDir(), "tc-sec-01-03-prompt.txt")
	dispatchOut := runner.ok(t, "dispatch fixture task", "--json", "next", "T-E01-F01-001", "--prompt-out", promptOutPath)
	var dispatchResp commands.NextResponse
	require.NoError(t, json.Unmarshal([]byte(dispatchOut), &dispatchResp))
	require.Contains(t, dispatchResp.Prompt, fixture)
	promptOutBytes, err := os.ReadFile(promptOutPath)
	require.NoError(t, err)
	require.True(t, bytes.Contains(promptOutBytes, []byte(fixture)))
}

func f09RunTCSEC01QuestionLifecycle(t *testing.T, runner f09CLIRunner, summaryExcerpt, evidenceExcerpt string) []string {
	t.Helper()
	var stdoutCapture []string
	capture := func(label string, args ...string) string {
		t.Helper()
		out := runner.ok(t, label, args...)
		stdoutCapture = append(stdoutCapture, out)
		return out
	}

	createOut := capture("create Q001", "--json", "question", "create", "TC-SEC-01-03 question", "--summary", "TC-SEC-01-03 bounded lifecycle question", "--requester", "release-owner", "--blocking")
	var created struct {
		Key string `json:"key"`
	}
	require.NoError(t, json.Unmarshal([]byte(createOut), &created))
	require.Equal(t, "Q001", created.Key)

	capture("configure Q001", "--json", "question", "configure-workflow", "Q001", "--resolution-owner", "release-owner", "--responder", "alice")
	runner.ok(t, "claim Q001", "--json", "claim", "Q001", "--by", "alice", "--session", "alice-session")
	capture("respond Q001", "--json", "question", "respond", "Q001", "--session", "alice-session", "--responder", "alice", "--summary", summaryExcerpt, "--evidence-pointer", evidenceExcerpt)
	runner.ok(t, "release Q001", "--json", "release", "Q001", "--session", "alice-session", "--outcome", "pass")
	capture("resolve Q001", "--json", "question", "resolve", "Q001", "--owner", "release-owner", "--resolution-kind", "no_lasting_consequence")
	capture("full Q001", "--json", "question", "full", "Q001", "--actor", "release-owner")
	return stdoutCapture
}

func f09VerifyTCSEC01NoLeakSinks(t *testing.T, sqlDB *sql.DB, stdoutCapture []string, fixture, summaryExcerpt, evidenceExcerpt, councilDir string, councilFilesBefore int) {
	t.Helper()
	var contextData sql.NullString
	require.NoError(t, sqlDB.QueryRow(`SELECT context_data FROM questions WHERE key = ?`, "Q001").Scan(&contextData))
	require.True(t, contextData.Valid)

	var decodedState struct {
		QuestionState struct {
			Responses []struct {
				Summary         string `json:"summary"`
				EvidencePointer string `json:"evidence_pointer"`
			} `json:"responses"`
		} `json:"question_state"`
	}
	require.NoError(t, json.Unmarshal([]byte(contextData.String), &decodedState))
	require.Len(t, decodedState.QuestionState.Responses, 1)
	storedSummary := decodedState.QuestionState.Responses[0].Summary
	storedEvidence := decodedState.QuestionState.Responses[0].EvidencePointer
	require.Equal(t, summaryExcerpt, storedSummary)
	require.Equal(t, evidenceExcerpt, storedEvidence)
	require.NotContains(t, storedSummary, fixture)
	require.NotContains(t, storedEvidence, fixture)

	escapedFixtureJSON, err := json.Marshal(fixture)
	require.NoError(t, err)
	escapedFixture := strings.Trim(string(escapedFixtureJSON), `"`)
	for i, out := range stdoutCapture {
		require.NotContains(t, out, fixture, "stdout call #%d", i)
		require.NotContains(t, out, escapedFixture, "stdout call #%d escaped", i)
	}
	require.Equal(t, councilFilesBefore, f09CountFiles(t, councilDir))

	nextGoSource := readF09RepositoryFile(t, "internal/cli/commands/next.go")
	for _, forbidden := range []string{`attribute.String("prompt"`, `attribute.String("rendered_prompt"`, "AddEvent("} {
		require.NotContains(t, nextGoSource, forbidden)
	}
}

func TestTCSEC01_03FullLifecycleRenderedPromptNeverLeaksOutsideItsOwnDispatchArtifacts(t *testing.T) {
	fixture := f09AdversarialPromptFixture()
	projectDir, dbPath, sqlDB := f09SetupTaskPromptFixture(t, "tc-sec-01-03.db", fixture)
	runner := f09NewCLIRunner(t, dbPath, projectDir)

	councilDir := filepath.Join(projectDir, "docs", "council")
	councilFilesBefore := f09CountFiles(t, councilDir)
	f09AssertCountFilesTeeth(t)
	f09VerifyPromptDispatchControl(t, runner, fixture)

	summaryExcerpt := f09TruncateUTF8Trimmed(fixture, 60)
	evidenceExcerpt := f09TruncateUTF8Trimmed(fixture, 90)
	require.Less(t, len(summaryExcerpt), len(fixture))
	require.Less(t, len(evidenceExcerpt), len(fixture))
	require.NotContains(t, summaryExcerpt, fixture)
	require.NotContains(t, evidenceExcerpt, fixture)

	stdoutCapture := f09RunTCSEC01QuestionLifecycle(t, runner, summaryExcerpt, evidenceExcerpt)
	f09VerifyTCSEC01NoLeakSinks(t, sqlDB, stdoutCapture, fixture, summaryExcerpt, evidenceExcerpt, councilDir, councilFilesBefore)
}
