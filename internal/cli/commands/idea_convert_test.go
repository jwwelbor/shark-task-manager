package commands

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"
)

type stubIdeaConvertIdeaSvc struct {
	idea       *models.Idea
	getErr     error
	convertErr error
	gotType    string
	gotKey     string
}

func (s *stubIdeaConvertIdeaSvc) GetIdea(context.Context, string) (*models.Idea, error) {
	return s.idea, s.getErr
}
func (s *stubIdeaConvertIdeaSvc) ConvertIdea(_ context.Context, _, convertedToType, convertedToKey string) error {
	s.gotType, s.gotKey = convertedToType, convertedToKey
	return s.convertErr
}

type stubIdeaConvertEpicSvc struct {
	epic  *models.Epic
	err   error
	input services.CreateEpicInput
}

func (s *stubIdeaConvertEpicSvc) CreateEpic(_ context.Context, input services.CreateEpicInput) (*models.Epic, error) {
	s.input = input
	return s.epic, s.err
}

type stubIdeaConvertFeatureSvc struct {
	feature *models.Feature
	err     error
	input   services.CreateFeatureInput
}

func (s *stubIdeaConvertFeatureSvc) CreateFeature(_ context.Context, input services.CreateFeatureInput) (*models.Feature, error) {
	s.input = input
	return s.feature, s.err
}

type stubIdeaConvertTaskSvc struct {
	task  *models.Task
	err   error
	input services.CreateTaskInput
}

func (s *stubIdeaConvertTaskSvc) CreateTask(_ context.Context, input services.CreateTaskInput) (*models.Task, bool, error) {
	s.input = input
	return s.task, false, s.err
}

func setupIdeaConvertMocks(t *testing.T, ideaSvc ideaConvertIdeaServicer, epicSvc ideaConvertEpicServicer, featSvc ideaConvertFeatureServicer, taskSvc ideaConvertTaskServicer) {
	t.Helper()
	origIdea, origEpic, origFeat, origTask := ideaConvertIdeaSvcOverride, ideaConvertEpicSvcOverride, ideaConvertFeatureSvcOverride, ideaConvertTaskSvcOverride
	origEpicFlag, origFeatFlag, origJSON := ideaConvertEpic, ideaConvertFeature, cli.GlobalConfig.JSON
	ideaConvertIdeaSvcOverride, ideaConvertEpicSvcOverride = ideaSvc, epicSvc
	ideaConvertFeatureSvcOverride, ideaConvertTaskSvcOverride = featSvc, taskSvc
	t.Cleanup(func() {
		ideaConvertIdeaSvcOverride, ideaConvertEpicSvcOverride = origIdea, origEpic
		ideaConvertFeatureSvcOverride, ideaConvertTaskSvcOverride = origFeat, origTask
		ideaConvertEpic, ideaConvertFeature, cli.GlobalConfig.JSON = origEpicFlag, origFeatFlag, origJSON
	})
}

func TestRunIdeaConvertEpic_SuccessAndErrors(t *testing.T) {
	desc := "Test description"
	ideaSvc := &stubIdeaConvertIdeaSvc{idea: &models.Idea{ID: 1, Key: "I-2026-01-01-01", Title: "Test Idea", Description: &desc, CreatedDate: time.Now(), Status: models.IdeaStatusNew}}
	epicSvc := &stubIdeaConvertEpicSvc{epic: &models.Epic{BaseEntity: models.BaseEntity{Key: "E42"}}}
	setupIdeaConvertMocks(t, ideaSvc, epicSvc, nil, nil)
	cli.GlobalConfig.JSON = true

	cmd := &cobra.Command{}
	cmd.SetContext(context.Background())
	out := captureFD(t, &os.Stdout, func() {
		require.NoError(t, runIdeaConvertEpic(cmd, []string{"I-2026-01-01-01"}))
	})
	require.Equal(t, "Test Idea", epicSvc.input.Title)
	require.Equal(t, "epic", ideaSvc.gotType)
	require.Equal(t, "E42", ideaSvc.gotKey)
	var parsed map[string]interface{}
	require.NoError(t, json.Unmarshal([]byte(out), &parsed))
	require.Equal(t, "E42", parsed["converted_to"])

	ideaSvc.getErr = errors.New("not found")
	require.ErrorContains(t, runIdeaConvertEpic(cmd, []string{"I-9999-99-99-99"}), "failed to get idea")
}

func TestRunIdeaConvertFeature_SuccessAndCreateError(t *testing.T) {
	desc := "Feature description"
	ideaSvc := &stubIdeaConvertIdeaSvc{idea: &models.Idea{ID: 2, Key: "I-2026-01-01-02", Title: "Feature Idea", Description: &desc}}
	featSvc := &stubIdeaConvertFeatureSvc{feature: &models.Feature{BaseEntity: models.BaseEntity{Key: "E10-F07"}}}
	setupIdeaConvertMocks(t, ideaSvc, nil, featSvc, nil)
	ideaConvertEpic = "E10"
	cli.GlobalConfig.JSON = true

	cmd := &cobra.Command{}
	cmd.SetContext(context.Background())
	out := captureFD(t, &os.Stdout, func() {
		require.NoError(t, runIdeaConvertFeature(cmd, []string{"I-2026-01-01-02"}))
	})
	require.Equal(t, "E10", featSvc.input.EpicKey)
	require.Equal(t, "feature", ideaSvc.gotType)
	require.Equal(t, "E10-F07", ideaSvc.gotKey)
	require.Contains(t, out, `"converted_to": "E10-F07"`)

	featSvc.err = errors.New("boom")
	require.ErrorContains(t, runIdeaConvertFeature(cmd, []string{"I-2026-01-01-02"}), "failed to create feature")
}

func TestRunIdeaConvertTask_SuccessAndConvertError(t *testing.T) {
	desc := "Task description"
	ideaSvc := &stubIdeaConvertIdeaSvc{idea: &models.Idea{ID: 3, Key: "I-2026-01-01-03", Title: "Task Idea", Description: &desc}}
	taskSvc := &stubIdeaConvertTaskSvc{task: &models.Task{BaseEntity: models.BaseEntity{Key: "T-E10-F02-009"}}}
	setupIdeaConvertMocks(t, ideaSvc, nil, nil, taskSvc)
	ideaConvertEpic, ideaConvertFeature = "E10", "E10-F02"
	cli.GlobalConfig.JSON = true

	cmd := &cobra.Command{}
	cmd.SetContext(context.Background())
	out := captureFD(t, &os.Stdout, func() {
		require.NoError(t, runIdeaConvertTask(cmd, []string{"I-2026-01-01-03"}))
	})
	require.Equal(t, "E10", taskSvc.input.EpicKey)
	require.Equal(t, "E10-F02", taskSvc.input.FeatureKey)
	require.Equal(t, "Task description", taskSvc.input.Description)
	require.Equal(t, "task", ideaSvc.gotType)
	require.Equal(t, "T-E10-F02-009", ideaSvc.gotKey)
	require.Contains(t, out, `"converted_to": "T-E10-F02-009"`)

	ideaSvc.convertErr = errors.New("already converted")
	require.ErrorContains(t, runIdeaConvertTask(cmd, []string{"I-2026-01-01-03"}), "failed to mark idea as converted")
}
