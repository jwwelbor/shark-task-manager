package research

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/projectdocs"
	"gopkg.in/yaml.v3"
)

type artifact struct {
	ResearchSchema int      `yaml:"research_schema"`
	Recipe         string   `yaml:"recipe"`
	Rigor          string   `yaml:"rigor"`
	Categories     []string `yaml:"categories"`
	SourceSet      []string `yaml:"source_set"`
	RelatedWork    *bool    `yaml:"related_work"`
}

// ValidateEntity checks the research report path, regular-file bounds, frontmatter,
// and required sections against the project's recipe catalog.
func ValidateEntity(projectRoot string, entity models.Entity) error {
	return ValidateEntityAt(projectRoot, projectRoot, entity)
}

// ValidateEntityAt uses projectRoot's catalog and validates the report in artifactRoot.
func ValidateEntityAt(projectRoot, artifactRoot string, entity models.Entity) error {
	return ValidateEntityAtContext(context.Background(), projectRoot, artifactRoot, entity)
}

// ValidateEntityAtContext validates research evidence with caller cancellation.
func ValidateEntityAtContext(ctx context.Context, projectRoot, artifactRoot string, entity models.Entity) error {
	_, err := ValidatedRigor(ctx, projectRoot, artifactRoot, entity)
	return err
}

// ValidatedRigor validates the research report and returns its rigor.
func ValidatedRigor(ctx context.Context, projectRoot, artifactRoot string, entity models.Entity) (string, error) {
	catalog, err := LoadCatalogContext(ctx, projectRoot)
	if err != nil {
		return "", failure(SourceCatalog, err)
	}
	canonicalRoot, err := filepath.EvalSymlinks(artifactRoot)
	if err != nil {
		return "", failure(SourcePath, fmt.Errorf("resolve research root: %w", err))
	}
	report, body, err := readReport(ctx, canonicalRoot, entity)
	if err != nil {
		return "", err
	}
	if err := validateReport(catalog, entity, report, body); err != nil {
		return "", failure(SourceValidation, err)
	}
	return report.Rigor, nil
}

func readReport(ctx context.Context, canonicalRoot string, entity models.Entity) (artifact, string, error) {
	paths, err := ArtifactPaths(canonicalRoot, entity)
	if err != nil {
		return artifact{}, "", failure(SourcePath, err)
	}
	relative, err := filepath.Rel(canonicalRoot, paths.Report)
	if err != nil || !filepath.IsLocal(relative) {
		return artifact{}, "", failure(SourceValidation, fmt.Errorf("research report %s is outside project", paths.Report))
	}
	data, err := projectdocs.ReadBounded(canonicalRoot, relative, projectdocs.MaxDocumentBytes)
	if err != nil {
		return artifact{}, "", fmt.Errorf("research report %s: %w", paths.Report, failure(SourceRead, err))
	}
	if entity.GetEntityType() == models.EntityTypeBug {
		if err := projectdocs.VerifyCommitted(ctx, canonicalRoot, relative, data); err != nil {
			return artifact{}, "", fmt.Errorf("research report: %w", failure(SourceRead, err))
		}
	}
	report, body, err := parseArtifact(paths.Report, data)
	if err != nil {
		return artifact{}, "", fmt.Errorf("research report: %w", failure(SourceValidation, err))
	}
	return report, body, nil
}

func validateReport(catalog *Catalog, entity models.Entity, report artifact, body string) error {
	recipe, err := validateRecipeHeader(catalog, entity, report)
	if err != nil {
		return err
	}
	sections, err := requiredReportSections(recipe, report, body)
	if err != nil {
		return err
	}
	for _, section := range sections {
		if !sectionHasContent(body, section) {
			return fmt.Errorf("research report: missing required section %q", section)
		}
	}
	return nil
}

func validateRecipeHeader(catalog *Catalog, entity models.Entity, report artifact) (Recipe, error) {
	if report.ResearchSchema != 0 && report.ResearchSchema != 2 {
		return Recipe{}, fmt.Errorf("research report has unsupported research_schema %d", report.ResearchSchema)
	}
	if report.Rigor == "" {
		return Recipe{}, fmt.Errorf("research report front matter must include rigor")
	}
	recipe, ok := catalog.Recipes[report.Recipe]
	if !ok {
		return Recipe{}, fmt.Errorf("unknown research recipe %q", report.Recipe)
	}
	if !contains(recipe.EntityTypes, string(entity.GetEntityType())) {
		return Recipe{}, fmt.Errorf("research recipe %q does not support entity type %q", report.Recipe, entity.GetEntityType())
	}
	if _, ok := recipe.Rigor[report.Rigor]; !ok {
		return Recipe{}, fmt.Errorf("research recipe %q does not define rigor %q", report.Recipe, report.Rigor)
	}
	if len(report.Categories) == 0 {
		return Recipe{}, fmt.Errorf("research recipe must select at least one category")
	}
	for _, cat := range report.Categories {
		if !contains(recipe.Categories, cat) {
			return Recipe{}, fmt.Errorf("research recipe %q does not define category %q", report.Recipe, cat)
		}
	}
	return recipe, nil
}

func requiredReportSections(recipe Recipe, report artifact, body string) ([]string, error) {
	sections := recipe.RequiredReportSections
	if report.ResearchSchema == 0 {
		if len(report.SourceSet) == 0 {
			return nil, fmt.Errorf("legacy research report must include source references")
		}
		if len(sections) == 0 || contains(sections, "Research checklist") {
			sections = []string{"Scope", "Capability map", "Ubiquitous vocabulary", "Findings", "Decisions", "Sources"}
		}
		return sections, nil
	}
	if report.RelatedWork == nil {
		return nil, fmt.Errorf("research report must include related_work")
	}
	if err := validateChecklistEvidence(body); err != nil {
		return nil, err
	}
	return sections, nil
}

func validateChecklistEvidence(body string) error {
	section, ok := extractSectionBody(body, "Research checklist")
	if !ok {
		return nil
	}
	for _, line := range strings.Split(section, "\n") {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "- [") {
			continue
		}
		if len(trimmed) < 5 || !strings.EqualFold(trimmed[3:4], "x") {
			return fmt.Errorf("research checklist item is unchecked: %q", trimmed)
		}
		if !strings.Contains(strings.ToLower(trimmed), "evidence:") {
			return fmt.Errorf("research checklist item is missing evidence: %q", trimmed)
		}
	}
	return nil
}

func parseArtifact(path string, data []byte) (artifact, string, error) {
	text := string(data)
	if !strings.HasPrefix(text, "---\n") && !strings.HasPrefix(text, "---\r\n") {
		return artifact{}, "", fmt.Errorf("%s is missing YAML front matter", path)
	}
	lines := strings.Split(text, "\n")
	end := -1
	for i := 1; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "---" {
			end = i
			break
		}
	}
	if end < 0 {
		return artifact{}, "", fmt.Errorf("%s has unclosed YAML front matter", path)
	}
	var value artifact
	if err := yaml.Unmarshal([]byte(strings.Join(lines[1:end], "\n")), &value); err != nil {
		return artifact{}, "", fmt.Errorf("parse %s front matter: %w", path, err)
	}
	if value.Recipe == "" {
		value.Recipe = "universal"
	}
	return value, strings.Join(lines[end+1:], "\n"), nil
}

func sectionHasContent(body, section string) bool {
	rest, ok := extractSectionBody(body, section)
	return ok && strings.TrimSpace(rest) != ""
}

func extractSectionBody(body, section string) (string, bool) {
	lines := strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n")
	want := strings.ToLower(strings.TrimSpace(section))
	start := -1
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "## ") {
			continue
		}
		heading := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(trimmed, "## ")))
		if heading == want {
			start = i + 1
			break
		}
	}
	if start < 0 {
		return "", false
	}
	end := len(lines)
	for i := start; i < len(lines); i++ {
		if strings.HasPrefix(strings.TrimSpace(lines[i]), "## ") {
			end = i
			break
		}
	}
	return strings.Join(lines[start:end], "\n"), true
}

func contains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}
