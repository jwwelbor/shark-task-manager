package commands

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/testcapture"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"
)

// ---------------------------------------------------------------------------
// MockChangeCardService — function-field pattern (no real DB)
// ---------------------------------------------------------------------------

// MockChangeCardService implements changeCardServicer for testing.
// Each method delegates to the corresponding Func field if set, otherwise
// returns a sensible default so callers don't panic on unimplemented methods.
type MockChangeCardService struct {
	CreateChangeCardFunc      func(ctx context.Context, input services.CreateChangeCardInput) (*models.ChangeCard, bool, error)
	GetChangeCardFunc         func(ctx context.Context, key string) (*models.ChangeCard, error)
	ListChangeCardsFunc       func(ctx context.Context, filters services.ChangeCardFilters) ([]*models.ChangeCard, error)
	UpdateChangeCardFunc      func(ctx context.Context, key string, updates services.ChangeCardUpdates) (*models.ChangeCard, error)
	DeleteChangeCardFunc      func(ctx context.Context, key string) error
	TransitionStatusFunc      func(ctx context.Context, key string, targetStatus string, opts services.TransitionOptions) (*services.TransitionResult, error)
	GetNextStatusFunc         func(ctx context.Context, key string) (*services.NextStatusInfo, error)
	GetNextStatusForCardFunc  func(card *models.ChangeCard) *services.NextStatusInfo
	GetOrchestratorActionFunc func(card *models.ChangeCard) *config.PopulatedAction
}

func (m *MockChangeCardService) CreateChangeCard(ctx context.Context, input services.CreateChangeCardInput) (*models.ChangeCard, bool, error) {
	if m.CreateChangeCardFunc != nil {
		return m.CreateChangeCardFunc(ctx, input)
	}
	return nil, false, fmt.Errorf("CreateChangeCard not implemented in mock")
}

func (m *MockChangeCardService) GetChangeCard(ctx context.Context, key string) (*models.ChangeCard, error) {
	if m.GetChangeCardFunc != nil {
		return m.GetChangeCardFunc(ctx, key)
	}
	return nil, fmt.Errorf("GetChangeCard not implemented in mock")
}

func (m *MockChangeCardService) GetChangeCardWithTags(ctx context.Context, key string) (*models.ChangeCard, []string, error) {
	if m.GetChangeCardFunc != nil {
		card, err := m.GetChangeCardFunc(ctx, key)
		if err != nil {
			return nil, nil, err
		}
		return card, []string{}, nil
	}
	return nil, nil, fmt.Errorf("GetChangeCardWithTags not implemented in mock")
}

func (m *MockChangeCardService) ListChangeCards(ctx context.Context, filters services.ChangeCardFilters) ([]*models.ChangeCard, error) {
	if m.ListChangeCardsFunc != nil {
		return m.ListChangeCardsFunc(ctx, filters)
	}
	return nil, fmt.Errorf("ListChangeCards not implemented in mock")
}

func (m *MockChangeCardService) UpdateChangeCard(ctx context.Context, key string, updates services.ChangeCardUpdates) (*models.ChangeCard, error) {
	if m.UpdateChangeCardFunc != nil {
		return m.UpdateChangeCardFunc(ctx, key, updates)
	}
	return nil, fmt.Errorf("UpdateChangeCard not implemented in mock")
}

func (m *MockChangeCardService) DeleteChangeCard(ctx context.Context, key string) error {
	if m.DeleteChangeCardFunc != nil {
		return m.DeleteChangeCardFunc(ctx, key)
	}
	return fmt.Errorf("DeleteChangeCard not implemented in mock")
}

func (m *MockChangeCardService) TransitionStatus(ctx context.Context, key string, targetStatus string, opts services.TransitionOptions) (*services.TransitionResult, error) {
	if m.TransitionStatusFunc != nil {
		return m.TransitionStatusFunc(ctx, key, targetStatus, opts)
	}
	return nil, fmt.Errorf("TransitionStatus not implemented in mock")
}

func (m *MockChangeCardService) GetNextStatus(ctx context.Context, key string) (*services.NextStatusInfo, error) {
	if m.GetNextStatusFunc != nil {
		return m.GetNextStatusFunc(ctx, key)
	}
	return nil, fmt.Errorf("GetNextStatus not implemented in mock")
}

func (m *MockChangeCardService) GetNextStatusForCard(card *models.ChangeCard) *services.NextStatusInfo {
	if m.GetNextStatusForCardFunc != nil {
		return m.GetNextStatusForCardFunc(card)
	}
	return &services.NextStatusInfo{}
}

func (m *MockChangeCardService) GetOrchestratorAction(card *models.ChangeCard) *config.PopulatedAction {
	if m.GetOrchestratorActionFunc != nil {
		return m.GetOrchestratorActionFunc(card)
	}
	return nil
}

// ---------------------------------------------------------------------------
// Test helpers
// ---------------------------------------------------------------------------

// injectMockChangeCardSvc sets the package-level override and returns a
// cleanup function that restores the original nil value.
func injectMockChangeCardSvc(t *testing.T, mock changeCardServicer) func() {
	t.Helper()
	changeCardSvcOverride = mock
	return func() { changeCardSvcOverride = nil }
}

// newChangeCmd returns a minimal cobra.Command (Context may be nil).
func newChangeCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "test"}
	cmd.Flags().String("size", "", "size")
	cmd.Flags().StringSlice("tag", nil, "tag")
	return cmd
}

// newChangeCmdWithCtx returns a minimal cobra.Command with a non-nil context.
// Use this for tests that call enrichment helpers (GetNoteService, GetContextService).
func newChangeCmdWithCtx() *cobra.Command {
	cmd := &cobra.Command{Use: "test"}
	cmd.SetContext(context.Background())
	return cmd
}

// suppressOutput redirects stdout/stderr for the duration of the test and
// discards everything written.  Call the returned restore func in defer.
func suppressOutput(t *testing.T) func() {
	t.Helper()
	_, stop, err := testcapture.CaptureStream(&os.Stdout, testcapture.NewDrainingPipe)
	require.NoError(t, err)
	origStderr := os.Stderr
	os.Stderr = os.Stdout
	return func() {
		os.Stderr = origStderr
		_ = stop()
	}
}

// captureOutput captures stdout during fn() and returns the captured bytes.
func captureOutput(t *testing.T, fn func()) []byte {
	t.Helper()
	reader, stop, err := testcapture.CaptureStream(&os.Stdout, testcapture.NewDrainingPipe)
	require.NoError(t, err)
	defer stop()

	fn()

	_ = stop()
	out, _ := io.ReadAll(reader)
	return out
}

// ---------------------------------------------------------------------------
// runChangeCreate tests
// ---------------------------------------------------------------------------

func TestRunChangeCreate_Success(t *testing.T) {
	restore := injectMockChangeCardSvc(t, &MockChangeCardService{
		CreateChangeCardFunc: func(ctx context.Context, input services.CreateChangeCardInput) (*models.ChangeCard, bool, error) {
			return &models.ChangeCard{BaseEntity: models.BaseEntity{Key: "CC-001", Title: input.Title}, Status: "proposed"}, false, nil
		},
	})
	defer restore()

	// Reset globals
	changeLinkKey = ""
	changeDescription = ""
	changePriority = 0
	changeRequestedBy = ""

	restore2 := suppressOutput(t)
	defer restore2()

	cmd := newChangeCmd()
	err := runChangeCreate(cmd, []string{"Add dark mode"})
	if err != nil {
		t.Errorf("expected no error, got %v", err)
	}
}

func TestRunChangeCreate_ServiceError(t *testing.T) {
	restore := injectMockChangeCardSvc(t, &MockChangeCardService{
		CreateChangeCardFunc: func(ctx context.Context, input services.CreateChangeCardInput) (*models.ChangeCard, bool, error) {
			return nil, false, fmt.Errorf("db error")
		},
	})
	defer restore()

	changeLinkKey = ""
	changeDescription = ""
	changePriority = 0
	changeRequestedBy = ""

	cmd := newChangeCmd()
	err := runChangeCreate(cmd, []string{"Add dark mode"})
	if err == nil {
		t.Fatal("expected error, got nil")
	}
}

func TestRunChangeCreate_JSONOutput(t *testing.T) {
	origJSON := cli.GlobalConfig.JSON
	cli.GlobalConfig.JSON = true
	defer func() { cli.GlobalConfig.JSON = origJSON }()

	restore := injectMockChangeCardSvc(t, &MockChangeCardService{
		CreateChangeCardFunc: func(ctx context.Context, input services.CreateChangeCardInput) (*models.ChangeCard, bool, error) {
			return &models.ChangeCard{BaseEntity: models.BaseEntity{Key: "CC-001", Title: "Test"}, Status: "proposed"}, false, nil
		},
	})
	defer restore()

	changeLinkKey = ""
	changeDescription = ""
	changePriority = 0
	changeRequestedBy = ""

	out := captureOutput(t, func() {
		cmd := newChangeCmd()
		_ = runChangeCreate(cmd, []string{"Test"})
	})

	if !bytes.Contains(out, []byte("CC-001")) {
		t.Errorf("expected JSON output to contain CC-001, got: %s", out)
	}
}

// ---------------------------------------------------------------------------
// runChangeGet tests
// ---------------------------------------------------------------------------

func TestRunChangeGet_Success(t *testing.T) {
	// Reset service singletons so GetNoteService/GetContextService re-initialize
	// (and fail gracefully if no DB is available).
	cli.ResetServices()
	defer cli.ResetServices()

	restore := injectMockChangeCardSvc(t, &MockChangeCardService{
		GetChangeCardFunc: func(ctx context.Context, key string) (*models.ChangeCard, error) {
			return &models.ChangeCard{BaseEntity: models.BaseEntity{Key: key, Title: "Some change"}, Status: "proposed"}, nil
		},
	})
	defer restore()

	restore2 := suppressOutput(t)
	defer restore2()

	cmd := newChangeCmdWithCtx()
	err := runChangeGet(cmd, []string{"CC-001"})
	if err != nil {
		t.Errorf("expected no error, got %v", err)
	}
}

func TestRunChangeGet_NotFound(t *testing.T) {
	restore := injectMockChangeCardSvc(t, &MockChangeCardService{
		GetChangeCardFunc: func(ctx context.Context, key string) (*models.ChangeCard, error) {
			return nil, fmt.Errorf("change-card not found: %s", key)
		},
	})
	defer restore()

	cmd := newChangeCmd()
	err := runChangeGet(cmd, []string{"CC-999"})
	if err == nil {
		t.Fatal("expected error, got nil")
	}
}

func TestRunChangeGet_JSONOutput(t *testing.T) {
	cli.ResetServices()
	defer cli.ResetServices()

	origJSON := cli.GlobalConfig.JSON
	cli.GlobalConfig.JSON = true
	defer func() { cli.GlobalConfig.JSON = origJSON }()

	restore := injectMockChangeCardSvc(t, &MockChangeCardService{
		GetChangeCardFunc: func(ctx context.Context, key string) (*models.ChangeCard, error) {
			return &models.ChangeCard{BaseEntity: models.BaseEntity{Key: "CC-042", Title: "JSON change"}, Status: "approved"}, nil
		},
	})
	defer restore()

	out := captureOutput(t, func() {
		cmd := newChangeCmdWithCtx()
		_ = runChangeGet(cmd, []string{"CC-042"})
	})

	if !bytes.Contains(out, []byte("CC-042")) {
		t.Errorf("expected JSON output to contain CC-042, got: %s", out)
	}
}

// ---------------------------------------------------------------------------
// runChangeList tests
// ---------------------------------------------------------------------------

func TestRunChangeList_Empty(t *testing.T) {
	restore := injectMockChangeCardSvc(t, &MockChangeCardService{
		ListChangeCardsFunc: func(ctx context.Context, filters services.ChangeCardFilters) ([]*models.ChangeCard, error) {
			return []*models.ChangeCard{}, nil
		},
	})
	defer restore()

	changeStatusFilter = ""
	changeLinkFilter = ""

	restore2 := suppressOutput(t)
	defer restore2()

	cmd := newChangeCmd()
	err := runChangeList(cmd, []string{})
	if err != nil {
		t.Errorf("expected no error, got %v", err)
	}
}

func TestRunChangeList_WithResults(t *testing.T) {
	restore := injectMockChangeCardSvc(t, &MockChangeCardService{
		ListChangeCardsFunc: func(ctx context.Context, filters services.ChangeCardFilters) ([]*models.ChangeCard, error) {
			return []*models.ChangeCard{
				{BaseEntity: models.BaseEntity{Key: "CC-001", Title: "First change"}, Status: "proposed"},
				{BaseEntity: models.BaseEntity{Key: "CC-002", Title: "Second change"}, Status: "approved"},
			}, nil
		},
	})
	defer restore()

	changeStatusFilter = ""
	changeLinkFilter = ""

	restore2 := suppressOutput(t)
	defer restore2()

	cmd := newChangeCmd()
	err := runChangeList(cmd, []string{})
	if err != nil {
		t.Errorf("expected no error, got %v", err)
	}
}

func TestRunChangeList_FilterRouting_EpicKey(t *testing.T) {
	var capturedFilters services.ChangeCardFilters
	restore := injectMockChangeCardSvc(t, &MockChangeCardService{
		ListChangeCardsFunc: func(ctx context.Context, filters services.ChangeCardFilters) ([]*models.ChangeCard, error) {
			capturedFilters = filters
			return []*models.ChangeCard{}, nil
		},
	})
	defer restore()

	changeLinkFilter = "E07"
	changeStatusFilter = ""
	defer func() { changeLinkFilter = "" }()

	restore2 := suppressOutput(t)
	defer restore2()

	cmd := newChangeCmd()
	_ = runChangeList(cmd, []string{})

	if capturedFilters.EpicKey != "E07" {
		t.Errorf("expected EpicKey=E07, got %q", capturedFilters.EpicKey)
	}
	if capturedFilters.FeatureKey != "" {
		t.Errorf("expected empty FeatureKey, got %q", capturedFilters.FeatureKey)
	}
}

func TestRunChangeList_FilterRouting_FeatureKey(t *testing.T) {
	var capturedFilters services.ChangeCardFilters
	restore := injectMockChangeCardSvc(t, &MockChangeCardService{
		ListChangeCardsFunc: func(ctx context.Context, filters services.ChangeCardFilters) ([]*models.ChangeCard, error) {
			capturedFilters = filters
			return []*models.ChangeCard{}, nil
		},
	})
	defer restore()

	changeLinkFilter = "E07-F03"
	changeStatusFilter = ""
	defer func() { changeLinkFilter = "" }()

	restore2 := suppressOutput(t)
	defer restore2()

	cmd := newChangeCmd()
	_ = runChangeList(cmd, []string{})

	if capturedFilters.FeatureKey != "E07-F03" {
		t.Errorf("expected FeatureKey=E07-F03, got %q", capturedFilters.FeatureKey)
	}
	if capturedFilters.EpicKey != "" {
		t.Errorf("expected empty EpicKey, got %q", capturedFilters.EpicKey)
	}
}

func TestRunChangeList_ServiceError(t *testing.T) {
	restore := injectMockChangeCardSvc(t, &MockChangeCardService{
		ListChangeCardsFunc: func(ctx context.Context, filters services.ChangeCardFilters) ([]*models.ChangeCard, error) {
			return nil, fmt.Errorf("database error")
		},
	})
	defer restore()

	changeStatusFilter = ""
	changeLinkFilter = ""

	cmd := newChangeCmd()
	err := runChangeList(cmd, []string{})
	if err == nil {
		t.Fatal("expected error, got nil")
	}
}

func TestRunChangeList_JSONOutput(t *testing.T) {
	origJSON := cli.GlobalConfig.JSON
	cli.GlobalConfig.JSON = true
	defer func() { cli.GlobalConfig.JSON = origJSON }()

	restore := injectMockChangeCardSvc(t, &MockChangeCardService{
		ListChangeCardsFunc: func(ctx context.Context, filters services.ChangeCardFilters) ([]*models.ChangeCard, error) {
			return []*models.ChangeCard{
				{BaseEntity: models.BaseEntity{Key: "CC-001", Title: "List item"}, Status: "proposed"},
			}, nil
		},
	})
	defer restore()

	changeStatusFilter = ""
	changeLinkFilter = ""

	out := captureOutput(t, func() {
		cmd := newChangeCmd()
		_ = runChangeList(cmd, []string{})
	})

	if !bytes.Contains(out, []byte("CC-001")) {
		t.Errorf("expected JSON output to contain CC-001, got: %s", out)
	}
}
