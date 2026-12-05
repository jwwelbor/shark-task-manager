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
		return failure(SourceCatalog, err)
	}
	paths, err := ArtifactPaths(checkoutRoot, entity)
	if err != nil {
		return failure(SourcePath, err)
	}
	relative, err := filepath.Rel(checkoutRoot, paths.Report)
	if err != nil || !filepath.IsLocal(relative) {
		return failure(SourcePath, fmt.Errorf("research report: report is outside project"))
	}
	data, err := projectdocs.ReadBoundedRoot(root, relative, projectdocs.MaxDocumentBytes)
	if err != nil {
		return fmt.Errorf("research report: %w", failure(SourceRead, err))
	}
	report, body, err := parseArtifact(paths.Report, data)
	if err != nil {
		return fmt.Errorf("research report: %w", failure(SourceValidation, err))
	}
	return failure(SourceValidation, validateReport(catalog, entity, report, body))
}
