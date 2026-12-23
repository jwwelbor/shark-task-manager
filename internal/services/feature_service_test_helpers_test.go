package services

import (
	"context"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
)

// featureWorkflowActionsConfigJSON is the feature workflow used by
// newTestFeatureWorkflowServiceWithActions: orchestrator_action on "active" only.
const featureWorkflowActionsConfigJSON = `{
  "feature_workflow": {
    "version": "1.0",
    "status_flow": {
      "draft": ["active", "archived"],
      "active": ["completed", "archived"],
      "completed": ["archived"],
      "archived": []
    },
    "status_metadata": {
      "draft": {
        "color": "gray",
        "description": "Feature created, not yet started",
        "phase": "planning"
      },
      "active": {
        "color": "blue",
        "description": "Feature in progress",
        "phase": "execution",
        "orchestrator_action": {
          "action": "spawn_agent",
          "agent_type": "developer",
          "skills": ["implementation", "test-driven-development"],
          "instruction_template": "Implement feature {id} following TDD approach."
        }
      },
      "completed": {
        "color": "green",
        "description": "All tasks complete",
        "phase": "done"
      },
      "archived": {
        "color": "gray",
        "description": "Feature archived",
        "phase": "done"
      }
    },
    "special_statuses": {
      "_start_": ["draft"],
      "_complete_": ["completed", "archived"],
      "_aggregation_": ["active"]
    }
  }
}`

// featureWorkflowCascadeConfigJSON is the task+feature workflow used by
// newTestFeatureWorkflowServiceWithCascade.
const featureWorkflowCascadeConfigJSON = `{
  "task_workflow": {
    "status_flow_version": "1.0",
    "special_statuses": {
      "_start_": ["todo"],
      "_complete_": ["completed"]
    },
    "status_flow": {
      "todo": ["completed"],
      "completed": []
    },
    "status_metadata": {
      "todo": {
        "phase": "planning",
        "progress_weight": 0.0
      },
      "completed": {
        "phase": "done",
        "progress_weight": 1.0
      }
    }
  },
  "feature_workflow": {
    "status_flow_version": "1.0",
    "status_flow": {
      "draft": ["active", "archived"],
      "active": ["completed"],
      "completed": ["archived"],
      "archived": []
    },
    "status_metadata": {
      "draft": {
        "phase": "planning"
      },
      "active": {
        "phase": "execution",
        "orchestrator_action": {
          "action": "cascade",
          "instruction_template": "Cascade from child progress"
        }
      },
      "completed": {
        "phase": "done"
      },
      "archived": {
        "phase": "done"
      }
    },
    "special_statuses": {
      "_start_": ["draft"],
      "_complete_": ["completed", "archived"],
      "_aggregation_": ["active"]
    }
  }
}`

// newFeatureSvcDefaultWorkflowForTest builds a FeatureService over the default
// test workflow with no task counter or epic lookup.
func newFeatureSvcDefaultWorkflowForTest(repo *mockFeatureRepo) *FeatureService {
	return NewFeatureService(repo, NewEntityService(newTestFeatureWorkflowService()), featureRepoAsEntityRepo(repo), nil, nil)
}

// newEpicLookupWithFilePathForTest returns a lookup yielding an active epic E01
// whose file_path is epicFilePath.
func newEpicLookupWithFilePathForTest(epicFilePath string) *mockFeatureEpicLookup {
	return &mockFeatureEpicLookup{
		getByKeyFn: func(ctx context.Context, key string) (*models.Epic, error) {
			slug := "content-ingestion"
			return &models.Epic{
				BaseEntity: models.BaseEntity{
					ID:       1,
					Key:      "E01",
					Title:    "Content Ingestion Epic Feature PRDs",
					FilePath: &epicFilePath,
					Slug:     &slug,
				},
				Status: models.EpicStatusActive,
			}, nil
		},
	}
}

// findTransitionByTargetForTest returns the transition whose target is target, or nil.
func findTransitionByTargetForTest(transitions []TransitionInfoWithAction, target string) *TransitionInfoWithAction {
	var found *TransitionInfoWithAction
	for i, tr := range transitions {
		if tr.TargetStatus == target {
			found = &transitions[i]
		}
	}
	return found
}

// emptyDisplayDataRepoForTest returns a repo whose display data is all empty JSON arrays.
func emptyDisplayDataRepoForTest() *mockFeatureRepo {
	return &mockFeatureRepo{
		getFeatureDisplayDataRawFn: func(ctx context.Context, featureID int64) (*repository.FeatureDisplayDataRaw, error) {
			return &repository.FeatureDisplayDataRaw{
				TasksJSON:         "[]",
				TaskBreakdownJSON: "[]",
				DocumentsJSON:     "[]",
				NotesJSON:         "[]",
			}, nil
		},
	}
}

// assertFeatureDisplayTasksForTest checks the tasks and breakdown of the populated display-data case.
func assertFeatureDisplayTasksForTest(t *testing.T, data *FeatureDisplayData) {
	t.Helper()
	if len(data.Tasks) != 2 {
		t.Fatalf("expected 2 tasks, got %d", len(data.Tasks))
	}
	if data.Tasks[0].Key != "T-E01-F01-001" {
		t.Errorf("expected task key T-E01-F01-001, got %s", data.Tasks[0].Key)
	}
	if string(data.Tasks[1].Status) != "in_progress" {
		t.Errorf("expected status in_progress, got %s", data.Tasks[1].Status)
	}
	if data.Tasks[1].AgentType == nil || *data.Tasks[1].AgentType != "developer" {
		t.Errorf("expected agent_type developer, got %v", data.Tasks[1].AgentType)
	}
	if data.Tasks[1].Priority != 5 {
		t.Errorf("expected priority 5, got %d", data.Tasks[1].Priority)
	}

	// Verify breakdown
	if data.StatusBreakdown["todo"] != 1 {
		t.Errorf("expected todo=1, got %d", data.StatusBreakdown["todo"])
	}
	if data.StatusBreakdown["in_progress"] != 1 {
		t.Errorf("expected in_progress=1, got %d", data.StatusBreakdown["in_progress"])
	}
}

// assertFeatureDisplayDocsAndNotesForTest checks the documents and notes of the populated display-data case.
func assertFeatureDisplayDocsAndNotesForTest(t *testing.T, data *FeatureDisplayData) {
	t.Helper()
	// Verify documents
	if len(data.RelatedDocs) != 1 {
		t.Fatalf("expected 1 document, got %d", len(data.RelatedDocs))
	}
	if data.RelatedDocs[0].Title != "Design Doc" {
		t.Errorf("expected doc title 'Design Doc', got %s", data.RelatedDocs[0].Title)
	}

	// Verify notes
	if len(data.Notes) != 1 {
		t.Fatalf("expected 1 note, got %d", len(data.Notes))
	}
	if data.Notes[0].Content != "Started work" {
		t.Errorf("expected note content 'Started work', got %s", data.Notes[0].Content)
	}
}
