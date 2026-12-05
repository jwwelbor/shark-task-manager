package commands

import (
	"bytes"
	"context"
	"fmt"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

// ---------------------------------------------------------------------------
// runChangeUpdate tests
// ---------------------------------------------------------------------------

func TestRunChangeUpdate_Success(t *testing.T) {
	restore := injectMockChangeCardSvc(t, &MockChangeCardService{
		UpdateChangeCardFunc: func(ctx context.Context, key string, updates services.ChangeCardUpdates) (*models.ChangeCard, error) {
			return &models.ChangeCard{BaseEntity: models.BaseEntity{Key: key, Title: "Updated title"}, Status: "proposed"}, nil
		},
	})
	defer restore()

	changeTitle = ""
	changeDescription = ""
	changePriority = 0
	changeRequestedBy = ""
	changeAssignedTo = ""

	restore2 := suppressOutput(t)
	defer restore2()

	cmd := newTestChangeUpdateCmd()
	err := runChangeUpdate(cmd, []string{"CC-001"})
	if err != nil {
		t.Errorf("expected no error, got %v", err)
	}
}

func TestRunChangeUpdate_ServiceError(t *testing.T) {
	restore := injectMockChangeCardSvc(t, &MockChangeCardService{
		UpdateChangeCardFunc: func(ctx context.Context, key string, updates services.ChangeCardUpdates) (*models.ChangeCard, error) {
			return nil, fmt.Errorf("change-card not found: %s", key)
		},
	})
	defer restore()

	changeTitle = ""
	changeDescription = ""
	changePriority = 0
	changeRequestedBy = ""
	changeAssignedTo = ""

	cmd := newTestChangeUpdateCmd()
	err := runChangeUpdate(cmd, []string{"CC-999"})
	if err == nil {
		t.Fatal("expected error, got nil")
	}
}

func TestRunChangeUpdate_JSONOutput(t *testing.T) {
	origJSON := cli.GlobalConfig.JSON
	cli.GlobalConfig.JSON = true
	defer func() { cli.GlobalConfig.JSON = origJSON }()

	newTitle := "Updated title"
	restore := injectMockChangeCardSvc(t, &MockChangeCardService{
		UpdateChangeCardFunc: func(ctx context.Context, key string, updates services.ChangeCardUpdates) (*models.ChangeCard, error) {
			return &models.ChangeCard{BaseEntity: models.BaseEntity{Key: "CC-005", Title: newTitle}, Status: "proposed"}, nil
		},
	})
	defer restore()

	changeTitle = newTitle
	changeDescription = ""
	changePriority = 0
	changeRequestedBy = ""
	changeAssignedTo = ""
	defer func() { changeTitle = "" }()

	out := captureOutput(t, func() {
		cmd := newTestChangeUpdateCmd()
		_ = cmd.Flags().Set("title", newTitle)
		_ = runChangeUpdate(cmd, []string{"CC-005"})
	})

	if !bytes.Contains(out, []byte("CC-005")) {
		t.Errorf("expected JSON output to contain CC-005, got: %s", out)
	}
}

// ---------------------------------------------------------------------------
// runChangeDelete tests
// ---------------------------------------------------------------------------

func TestRunChangeDelete_Force_Success(t *testing.T) {
	restore := injectMockChangeCardSvc(t, &MockChangeCardService{
		DeleteChangeCardFunc: func(ctx context.Context, key string) error {
			return nil
		},
	})
	defer restore()

	changeForce = true
	defer func() { changeForce = false }()

	restore2 := suppressOutput(t)
	defer restore2()

	cmd := newChangeCmd()
	err := runChangeDelete(cmd, []string{"CC-001"})
	if err != nil {
		t.Errorf("expected no error, got %v", err)
	}
}

func TestRunChangeDelete_Force_NotFound(t *testing.T) {
	restore := injectMockChangeCardSvc(t, &MockChangeCardService{
		DeleteChangeCardFunc: func(ctx context.Context, key string) error {
			return fmt.Errorf("change-card not found: %s", key)
		},
	})
	defer restore()

	changeForce = true
	defer func() { changeForce = false }()

	cmd := newChangeCmd()
	err := runChangeDelete(cmd, []string{"CC-999"})
	if err == nil {
		t.Fatal("expected error, got nil")
	}
}

func TestRunChangeDelete_Force_JSONOutput(t *testing.T) {
	origJSON := cli.GlobalConfig.JSON
	cli.GlobalConfig.JSON = true
	defer func() { cli.GlobalConfig.JSON = origJSON }()

	restore := injectMockChangeCardSvc(t, &MockChangeCardService{
		DeleteChangeCardFunc: func(ctx context.Context, key string) error {
			return nil
		},
	})
	defer restore()

	changeForce = true
	defer func() { changeForce = false }()

	out := captureOutput(t, func() {
		cmd := newChangeCmd()
		_ = runChangeDelete(cmd, []string{"CC-003"})
	})

	if !bytes.Contains(out, []byte("CC-003")) {
		t.Errorf("expected JSON output to contain CC-003, got: %s", out)
	}
}

func TestRunChangeDelete_NoForce_NotFound(t *testing.T) {
	restore := injectMockChangeCardSvc(t, &MockChangeCardService{
		GetChangeCardFunc: func(ctx context.Context, key string) (*models.ChangeCard, error) {
			return nil, fmt.Errorf("change-card not found: %s", key)
		},
	})
	defer restore()

	changeForce = false

	cmd := newChangeCmd()
	err := runChangeDelete(cmd, []string{"CC-999"})
	if err == nil {
		t.Fatal("expected error for not-found get, got nil")
	}
}

// ---------------------------------------------------------------------------
// runChangeApprove tests — success path only (error paths call os.Exit)
// ---------------------------------------------------------------------------

func TestRunChangeApprove_Success(t *testing.T) {
	restore := injectMockChangeCardSvc(t, &MockChangeCardService{
		TransitionStatusFunc: func(ctx context.Context, key string, targetStatus string, opts services.TransitionOptions) (*services.TransitionResult, error) {
			return &services.TransitionResult{EntityKey: key, ToStatus: "approved", Transitioned: true}, nil
		},
	})
	defer restore()

	restore2 := suppressOutput(t)
	defer restore2()

	cmd := newChangeCmd()
	err := runChangeApprove(cmd, []string{"CC-001"})
	if err != nil {
		t.Errorf("expected no error on approve success, got %v", err)
	}
}

func TestRunChangeApprove_JSONOutput(t *testing.T) {
	origJSON := cli.GlobalConfig.JSON
	cli.GlobalConfig.JSON = true
	defer func() { cli.GlobalConfig.JSON = origJSON }()

	restore := injectMockChangeCardSvc(t, &MockChangeCardService{
		TransitionStatusFunc: func(ctx context.Context, key string, targetStatus string, opts services.TransitionOptions) (*services.TransitionResult, error) {
			return &services.TransitionResult{EntityKey: "CC-007", ToStatus: "approved", Transitioned: true}, nil
		},
		GetChangeCardFunc: func(ctx context.Context, key string) (*models.ChangeCard, error) {
			return &models.ChangeCard{BaseEntity: models.BaseEntity{Key: "CC-007", Title: "Approve me"}, Status: "approved"}, nil
		},
	})
	defer restore()

	out := captureOutput(t, func() {
		cmd := newChangeCmd()
		_ = runChangeApprove(cmd, []string{"CC-007"})
	})

	if !bytes.Contains(out, []byte("CC-007")) {
		t.Errorf("expected JSON output to contain CC-007, got: %s", out)
	}
}
