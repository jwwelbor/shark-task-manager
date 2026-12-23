package commands

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	"github.com/jwwelbor/shark-task-manager/internal/repository/repoerr"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"
)

type stubEpicMutationSvc struct {
	getErr      error
	epic        *models.Epic
	features    []*models.Feature
	getFeatErr  error
	deleteErr   error
	updateErr   error
	completeRes *services.EpicCompleteResult
}

func (s *stubEpicMutationSvc) GetEpic(context.Context, string) (*models.Epic, error) {
	return s.epic, s.getErr
}
func (s *stubEpicMutationSvc) GetEpicWithTags(context.Context, string) (*models.Epic, []string, error) {
	return s.epic, nil, s.getErr
}
func (s *stubEpicMutationSvc) GetFeatures(context.Context, string) ([]*models.Feature, error) {
	return s.features, s.getFeatErr
}
func (s *stubEpicMutationSvc) CreateEpic(context.Context, services.CreateEpicInput) (*models.Epic, error) {
	return s.epic, nil
}
func (s *stubEpicMutationSvc) UpdateEpic(context.Context, string, services.EpicUpdates) (*models.Epic, error) {
	return s.epic, s.updateErr
}
func (s *stubEpicMutationSvc) DeleteEpic(context.Context, string) error { return s.deleteErr }
func (s *stubEpicMutationSvc) RenameKey(context.Context, string, string) error {
	return nil
}
func (s *stubEpicMutationSvc) CompleteEpic(context.Context, string, bool, string) (*services.EpicCompleteResult, error) {
	return s.completeRes, s.getErr
}

func TestPerformEpicDeleteAndUpdate_ClassifyErrors(t *testing.T) {
	origSvc := epicSvcOverride
	origJSON := cli.GlobalConfig.JSON
	t.Cleanup(func() {
		epicSvcOverride = origSvc
		cli.GlobalConfig.JSON = origJSON
	})
	cli.GlobalConfig.JSON = false

	cases := []struct {
		name string
		err  error
		want int
	}{
		{name: "deadline_exceeded", err: context.DeadlineExceeded, want: 2},
		{name: "db_failure", err: fmt.Errorf("epic E01 does not exist: %w", repoerr.ErrDatabaseFailure), want: 2},
		{name: "unmarked_wrapped_db", err: fmt.Errorf("epic E01 does not exist: %w", errors.New("sql: database is closed")), want: 2},
		{name: "not_found", err: fmt.Errorf("epic E01: %w", repository.ErrNotFound), want: 1},
	}

	for _, tc := range cases {
		t.Run("delete/"+tc.name, func(t *testing.T) {
			epicSvcOverride = &stubEpicMutationSvc{getErr: tc.err}
			var got error
			_ = captureFD(t, &os.Stderr, func() {
				got = performEpicDelete(context.Background(), "E01", false)
			})
			var exitErr *cli.ExitError
			require.ErrorAs(t, got, &exitErr)
			require.Equal(t, tc.want, exitErr.Code)
		})
		t.Run("update/"+tc.name, func(t *testing.T) {
			epicSvcOverride = &stubEpicMutationSvc{getErr: tc.err}
			var got error
			_ = captureFD(t, &os.Stderr, func() {
				got = performEpicUpdate(context.Background(), "E01", &cobra.Command{})
			})
			var exitErr *cli.ExitError
			require.ErrorAs(t, got, &exitErr)
			require.Equal(t, tc.want, exitErr.Code)
		})
	}
}
