package research

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/projectdocs"
)

// ValidateEntityInRoot validates the report an entity's checkout holds, read
// through root, with the parent project's recipe catalog. The report may be an
// ordinary uncommitted file; it cannot be reached through a link that leaves
// the root. checkoutRoot is the path root names.
func ValidateEntityInRoot(ctx context.Context, projectRoot, checkoutRoot string, root *os.Root, entity models.Entity) error {
	catalog, err := LoadCatalogContext(ctx, projectRoot)
	if err != nil {
		return err
	}
	paths, err := ArtifactPaths(checkoutRoot, entity)
	if err != nil {
		return err
	}
	relative, err := filepath.Rel(checkoutRoot, paths.Report)
	if err != nil || !filepath.IsLocal(relative) {
		return fmt.Errorf("research report: report is outside project")
	}
	data, err := projectdocs.ReadBoundedRoot(root, relative, projectdocs.MaxDocumentBytes)
	if err != nil {
		return fmt.Errorf("research report: %w", err)
	}
	report, body, err := parseArtifact(paths.Report, data)
	if err != nil {
		return fmt.Errorf("research report: %w", err)
	}
	if report.ResearchSchema == 0 {
		return validateLegacyReport(catalog, entity, report, body)
	}
	if report.ResearchSchema != 2 {
		return fmt.Errorf("research report has unsupported research_schema %d", report.ResearchSchema)
	}
	return validateV2Report(catalog, entity, report, body)
}
