package cli

import (
	"context"
	"fmt"

	"github.com/jwwelbor/shark-task-manager/internal/repository"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

// GetParkingResumeService returns a ParkingResumeService wired to the global
// database, entity registry and workflow service.
// Panics on DB failure (matching existing GetDB pattern for CLI entry points).
func GetParkingResumeService() *services.ParkingResumeService {
	db, err := GetDB(context.Background())
	if err != nil {
		panic(fmt.Sprintf("failed to get database for ParkingResumeService: %v", err))
	}
	return services.NewParkingResumeService(GetWorkflowService(), GetEntityRegistry(), repository.NewEntityHistoryRepository(db))
}
