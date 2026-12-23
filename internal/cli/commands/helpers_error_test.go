package commands

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	"github.com/jwwelbor/shark-task-manager/internal/repository/repoerr"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/testcapture"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"
)

func captureFD(t *testing.T, target **os.File, fn func()) string {
	t.Helper()
	orig := *target
	r, w, err := testcapture.NewDrainingPipe()
	require.NoError(t, err)
	*target = w
	fn()
	require.NoError(t, w.Close())
	*target = orig
	var buf bytes.Buffer
	_, err = io.Copy(&buf, r)
	require.NoError(t, err)
	require.NoError(t, r.Close())
	return buf.String()
}

func TestClassifyCommandError_NotFoundVsTimeoutAndDB(t *testing.T) {
	origJSON := cli.GlobalConfig.JSON
	t.Cleanup(func() { cli.GlobalConfig.JSON = origJSON })

	t.Run("exit_error_passthrough_silent_all_helpers", func(t *testing.T) {
		cli.GlobalConfig.JSON = true
		for _, code := range []int{1, 2, 3} {
			orig := cli.NewSilentExitError(code, fmt.Errorf("already classified %d", code))
			var got1, got2, got3 error
			stdout := captureFD(t, &os.Stdout, func() {
				got1 = classifyCommandError(orig, "feature", "E01-F01")
				got2 = handleServiceError(orig, "feature", "E01-F01")
				got3 = handleEntityServiceError(&cobra.Command{}, nil, orig, models.EntityTypeFeature, "E01-F01")
			})
			require.Same(t, orig, got1)
			require.Same(t, orig, got2)
			require.Same(t, orig, got3)
			require.Empty(t, stdout)
		}
	})

	cases := []struct {
		name         string
		err          error
		wantClassify int
		wantHandle   int
		wantNoDNE    bool
	}{
		{name: "db_failure", err: fmt.Errorf("epic E01 does not exist: %w", repoerr.ErrDatabaseFailure), wantClassify: 2, wantHandle: 2, wantNoDNE: true},
		{name: "deadline_exceeded", err: fmt.Errorf("lookup: %w", context.DeadlineExceeded), wantClassify: 2, wantHandle: 2, wantNoDNE: true},
		{name: "canceled", err: fmt.Errorf("lookup: %w", context.Canceled), wantClassify: 2, wantHandle: 2, wantNoDNE: true},
		{name: "wrapped_unmarked_db_error", err: fmt.Errorf("feature E99-F99 does not exist: %w", errors.New("sql: database is closed")), wantClassify: 2, wantHandle: 2, wantNoDNE: true},
		{name: "wrapped_repo_not_found", err: fmt.Errorf("epic E99 does not exist: %w", repository.ErrNotFound), wantClassify: 1, wantHandle: 1},
		{name: "wrapped_sql_no_rows", err: fmt.Errorf("task not found: %w", sql.ErrNoRows), wantClassify: 1, wantHandle: 1},
		{name: "services_not_found", err: &services.NotFoundError{Name: "tag-x"}, wantClassify: 1, wantHandle: 1},
		{name: "leaf_text_does_not_exist", err: errors.New("feature does not exist: E07-F01"), wantClassify: 2, wantHandle: 1},
		{name: "already_exists", err: errors.New("epic already exists"), wantClassify: 3, wantHandle: 3},
		{name: "invalid_transition", err: errors.New("invalid transition from todo"), wantClassify: 3, wantHandle: 3},
		{name: "generic_db", err: errors.New("database connection failed"), wantClassify: 2, wantHandle: 2},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assertClassifyCase(t, tc.err, tc.wantClassify, tc.wantHandle, tc.wantNoDNE)
		})
	}
}

func assertClassifyCase(t *testing.T, err error, wantClassify, wantHandle int, wantNoDNE bool) {
	t.Helper()
	cli.GlobalConfig.JSON = false
	var errC, errH error
	outC := captureFD(t, &os.Stderr, func() { errC = classifyCommandError(err, "feature", "E99-F99") })
	var exitC *cli.ExitError
	require.ErrorAs(t, errC, &exitC)
	require.Equal(t, wantClassify, exitC.Code)
	require.True(t, exitC.Silent)
	if wantNoDNE {
		require.NotContains(t, outC, "not found:")
	}

	outH := captureFD(t, &os.Stderr, func() { errH = handleServiceError(err, "feature", "E99-F99") })
	var exitH *cli.ExitError
	require.ErrorAs(t, errH, &exitH)
	require.Equal(t, wantHandle, exitH.Code)
	require.True(t, exitH.Silent)
	if wantNoDNE {
		require.NotContains(t, outH, "not found:")
	}
}

func TestSafeCallGetter_RecoversOnlyDBInitPanics(t *testing.T) {
	_, err := safeCallGetter(func() int {
		panic("failed to get database: boom")
	})
	var exitErr *cli.ExitError
	require.ErrorAs(t, err, &exitErr)
	require.Equal(t, 2, exitErr.Code)

	require.PanicsWithValue(t, "unexpected bug", func() {
		_, _ = safeCallGetter(func() int { panic("unexpected bug") })
	})
}

func TestEmitNotFoundError_TechDebtUsesTDCommand(t *testing.T) {
	origJSON, origNoColor := cli.GlobalConfig.JSON, cli.GlobalConfig.NoColor
	t.Cleanup(func() {
		cli.GlobalConfig.JSON = origJSON
		cli.GlobalConfig.NoColor = origNoColor
	})
	cli.GlobalConfig.JSON = false
	cli.GlobalConfig.NoColor = true

	var errOut string
	stdOut := captureFD(t, &os.Stdout, func() {
		errOut = captureFD(t, &os.Stderr, func() {
			emitNotFoundError("tech_debt", "TD-001")
		})
	})
	require.Contains(t, errOut, "Tech Debt not found: TD-001")
	require.Contains(t, stdOut, "shark td list")
	require.NotContains(t, errOut+stdOut, "tech_debt")
	require.NotContains(t, errOut+stdOut, "Tech_debt")
}

func TestClassifyError_PassesThroughFieldNotFoundError(t *testing.T) {
	origJSON, origNoColor := cli.GlobalConfig.JSON, cli.GlobalConfig.NoColor
	t.Cleanup(func() {
		cli.GlobalConfig.JSON = origJSON
		cli.GlobalConfig.NoColor = origNoColor
	})
	cli.GlobalConfig.JSON, cli.GlobalConfig.NoColor = true, true

	fieldErr := &cli.FieldNotFoundError{Field: "nonexistent"}
	var gotClassify, gotHandle, gotEntity error
	out := captureFD(t, &os.Stdout, func() {
		gotClassify = classifyCommandError(fieldErr, "feature", "E01-F01")
		gotHandle = handleServiceError(fieldErr, "feature", "E01-F01")
		gotEntity = handleEntityServiceError(nil, nil, fieldErr, "feature", "E01-F01")
	})
	require.Same(t, fieldErr, gotClassify)
	require.Same(t, fieldErr, gotHandle)
	require.Same(t, fieldErr, gotEntity)
	require.Empty(t, out)
}
