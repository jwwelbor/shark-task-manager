package research

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/projectdocs"
	"github.com/stretchr/testify/require"
)

func TestArtifactPaths_AllWorkflowEntityTypes(t *testing.T) {
	root := t.TempDir()
	for _, entity := range researchEntities() {
		t.Run(string(entity.GetEntityType()), func(t *testing.T) {
			paths, err := ArtifactPaths(root, entity)
			if err != nil {
				t.Fatalf("ArtifactPaths() error = %v", err)
			}
			if entity.GetEntityType() == models.EntityTypeEpic || entity.GetEntityType() == models.EntityTypeFeature {
				if filepath.Base(paths.Report) != "research-report.md" {
					t.Fatalf("expected directory-local report, got %+v", paths)
				}
				return
			}
			if filepath.Base(paths.Report) != entity.GetKey()+".research-report.md" {
				t.Fatalf("expected sidecar report for %s, got %s", entity.GetKey(), paths.Report)
			}
		})
	}
}

func TestValidateEntity_V2(t *testing.T) {
	root := t.TempDir()
	entity := taskEntity()
	paths, err := ArtifactPaths(root, entity)
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Dir(paths.Report), 0o755))

	tests := []struct {
		name    string
		report  string
		wantErr string
	}{
		{"valid v2 task report", validV2TaskReport(), ""},
		{"missing front matter", "# Just markdown\n", "missing YAML front matter"},
		{"missing required section", strings.Replace(validV2TaskReport(), "## Scope\nAdvance this task through the existing runner transition.\n", "", 1), "missing required section \"Scope\""},
		{"missing related_work", strings.Replace(validV2TaskReport(), "related_work: false\n", "", 1), "must include related_work"},
		{"unknown category", strings.Replace(validV2TaskReport(), "categories: [backend]", "categories: [unknown]", 1), "does not define category"},
		{"unsupported schema", strings.Replace(validV2TaskReport(), "research_schema: 2", "research_schema: 3", 1), "unsupported research_schema"},
		{"unknown rigor", strings.Replace(validV2TaskReport(), "rigor: simple", "rigor: mythical", 1), "does not define rigor"},
		{"missing rigor", strings.Replace(validV2TaskReport(), "rigor: simple\n", "", 1), "front matter must include rigor"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.NoError(t, os.WriteFile(paths.Report, []byte(tt.report), 0o644))
			err := ValidateEntity(root, entity)
			if tt.wantErr == "" {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, tt.wantErr)
			}
		})
	}
}

func TestValidateEntity_RejectsSymlinkAndOutsideProjectPath(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "project")
	outside := filepath.Join(base, "outside")
	require.NoError(t, os.MkdirAll(outside, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(outside, "research-report.md"), []byte(validV2TaskReport()), 0o644))

	t.Run("outside path", func(t *testing.T) {
		require.NoError(t, os.MkdirAll(root, 0o755))
		rel := "../outside/feature.md"
		entity := &models.Feature{BaseEntity: models.BaseEntity{Key: "E01-F01", FilePath: &rel}}
		err := ValidateEntity(root, entity)
		require.ErrorContains(t, err, "outside project")
	})

	t.Run("symlink escaping root", func(t *testing.T) {
		entity := taskEntity()
		paths, err := ArtifactPaths(root, entity)
		require.NoError(t, err)
		require.NoError(t, os.MkdirAll(filepath.Dir(paths.Report), 0o755))
		if err := os.Symlink(filepath.Join(outside, "research-report.md"), paths.Report); err != nil {
			t.Skipf("symlink unavailable: %v", err)
		}
		err = ValidateEntity(root, entity)
		require.Error(t, err)
	})
}

func TestValidateEntity_AcceptsLegacyReportWithoutPlan(t *testing.T) {
	root := t.TempDir()
	entity := taskEntity()
	paths, err := ArtifactPaths(root, entity)
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Dir(paths.Report), 0o755))
	require.NoError(t, os.WriteFile(paths.Report, []byte(legacyReport(entity)), 0o644))
	require.NoError(t, ValidateEntity(root, entity))
}

func TestLoadCatalog_UsesConfiguredV1SharkDataPath(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, ".sharkconfig.json"), []byte(`{"shark_data_path":"custom-data"}`), 0o644))
	catalogPath := filepath.Join(root, "custom-data", "research", "recipes.yaml")
	require.NoError(t, os.MkdirAll(filepath.Dir(catalogPath), 0o755))
	data := "version: 1.0\nrecipes:\n  custom:\n    entity_types: [task]\n    required_plan_sections: [Scope]\n    required_report_sections: [Scope]\n    categories: [backend]\n    rigor:\n      simple:\n        description: test\n"
	require.NoError(t, os.WriteFile(catalogPath, []byte(data), 0o644))
	catalog, err := LoadCatalog(root)
	require.NoError(t, err)
	if _, ok := catalog.Recipes["custom"]; !ok {
		t.Fatal("LoadCatalog() did not use the configured shark_data_path")
	}
}

func TestValidateEntityAtContextRejectsCancellationBeforeCatalogRead(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, ".sharkconfig.json"), []byte("{"), 0o644))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := ValidateEntityAtContext(ctx, root, root, taskEntity())
	require.ErrorIs(t, err, context.Canceled)
}

func TestBugResearchRejectsOversizedReportBeforeReading(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "docs", "plan", "bugs")
	require.NoError(t, os.MkdirAll(dir, 0o700))
	path := filepath.Join(dir, "B001.research-report.md")
	file, err := os.Create(path)
	require.NoError(t, err)
	require.NoError(t, file.Truncate(projectdocs.MaxDocumentBytes+1))
	require.NoError(t, file.Close())
	bug := &models.Bug{BaseEntity: models.BaseEntity{Key: "B001", FilePath: stringPtr("docs/plan/bugs/B001.md")}}
	err = ValidateEntity(root, bug)
	require.ErrorContains(t, err, "bounded regular file")
}

func taskEntity() models.Entity {
	return &models.Task{BaseEntity: models.BaseEntity{Key: "T-E01-F01-001", FilePath: stringPtr("docs/plan/E01/F01/tasks/T-E01-F01-001.md")}, Status: "research"}
}

func validV2TaskReport() string {
	return "---\nresearch_schema: 2\nrigor: simple\ncategories: [backend]\nrelated_work: false\n---\n# Research report\n\n## Scope\nAdvance this task through the existing runner transition.\n\n## Research checklist\n- [x] `scope_vocabulary` — Evidence: `tasks/T-E01-F01-001.md`.\n\n## Findings\nThe task uses the established runner transition.\n\n## Decisions\nExtend the established runner transition.\n\n## Sources\n- `tasks/T-E01-F01-001.md`\n"
}

func legacyReport(entity models.Entity) string {
	return "---\nentity_key: " + entity.GetKey() + "\nentity_type: task\nrecipe: universal\nrigor: simple\ncategories: [backend]\nsource_set: [internal/runner]\nrelated_work: false\n---\n# Research report\n\n## Scope\nLegacy task scope.\n\n## Capability map\nNo related work applies.\n\n## Ubiquitous vocabulary\nTask: atomic work.\n\n## Findings\nUse the established runner.\n\n## Decisions\nExtend the established runner.\n\n## Sources\n- `internal/runner`\n"
}

func researchEntities() []models.Entity {
	file := stringPtr("docs/plan/entity.md")
	base := func(key string) models.BaseEntity { return models.BaseEntity{Key: key, FilePath: file} }
	return []models.Entity{
		&models.Epic{BaseEntity: base("E01")},
		&models.Feature{BaseEntity: base("E01-F01")},
		&models.Task{BaseEntity: base("T-E01-F01-001")},
		&models.Bug{BaseEntity: base("B001")},
		&models.ChangeCard{BaseEntity: base("CC-001")},
		&models.TechDebt{BaseEntity: base("TD-001")},
		&models.Sprint{Key: "S001", FilePath: "docs/plan/sprints/S001.md"},
	}
}

func stringPtr(value string) *string { return &value }

func TestNB4_ExtractSectionBodyExactHeadingMatch(t *testing.T) {
	body := "Inline mention of ## Scope should not match.\n\n### Research checklist\n- [ ] ignored h3\n\n## Scope extra\nWrong prefix.\n\n## Scope\nReal scope content.\n\n## Findings\nReal findings.\n"
	got, ok := extractSectionBody(body, "Scope")
	require.True(t, ok)
	require.Equal(t, "Real scope content.\n", got)

	_, ok = extractSectionBody(body, "Research checklist")
	require.False(t, ok, "h3 subsection must not satisfy h2 Research checklist lookup")
}
