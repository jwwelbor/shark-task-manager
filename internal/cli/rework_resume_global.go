package cli

import (
	"context"
	"fmt"

	"github.com/jwwelbor/shark-task-manager/internal/repository"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

// GetReworkResumeService returns a ReworkResumeService over the global
// database. Creates a new instance each call (lightweight, no shared state).
func GetReworkResumeService(ctx context.Context) (*services.ReworkResumeService, error) {
	db, err := GetDB(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to get database for ReworkResumeService: %w", err)
	}
	return services.NewReworkResumeService(GetEntityRegistry(), repository.NewEntityNoteRepository(db), repository.NewEntityHistoryRepository(db))
}
