package runner

import (
	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
)

// reworkPhaseWorkflowSvc gives legacy test fixtures' synthetic todo step a
// determinate phase while preserving the embedded workflow's other settings.
func reworkPhaseWorkflowSvc() *workflow.Service {
	task := workflow.NewService("").GetWorkflow()
	if task.StatusMetadata == nil {
		task.StatusMetadata = make(map[string]config.StatusMetadata)
	}
	task.StatusMetadata["todo"] = config.StatusMetadata{Phase: "development"}
	return workflow.NewServiceFromMultiLevel(&config.MultiLevelWorkflow{Task: task})
}
