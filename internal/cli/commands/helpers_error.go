package commands

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	"github.com/jwwelbor/shark-task-manager/internal/repository/repoerr"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/spf13/cobra"
)

// commandContext returns cmd.Context() or context.Background() when cmd or its
// context is nil (for example in direct unit-test calls with &cobra.Command{}).
func commandContext(cmd *cobra.Command) context.Context {
	if cmd == nil || cmd.Context() == nil {
		return context.Background()
	}
	return cmd.Context()
}

// initCommandDB ensures the global database connection is initialized before
// starting a command query timeout or calling panicking cli.Get*Service()
// accessors. Returns a typed exit-2 error instead of panicking on DB failure.
func initCommandDB() error {
	if _, err := cli.GetDB(context.Background()); err != nil {
		return cli.NewExitError(2, fmt.Errorf("failed to initialize database: %w", err))
	}
	return nil
}

// safeCallGetter invokes a service getter closure, converting database-init
// panics from production cli.Get*Service() accessors into a typed exit-2 error.
// Non-database panics are re-panicked unchanged.
func safeCallGetter[T any](fn func() T) (res T, err error) {
	defer func() {
		if r := recover(); r != nil {
			msg := fmt.Sprint(r)
			if strings.Contains(msg, "failed to get database") {
				err = cli.NewExitError(2, fmt.Errorf("%s", msg))
				return
			}
			panic(r)
		}
	}()
	return fn(), nil
}

func isSystemOrTimeoutError(err error) bool {
	return repoerr.IsDatabaseFailure(err) ||
		errors.Is(err, context.DeadlineExceeded) ||
		errors.Is(err, context.Canceled)
}

func isNotFoundSentinel(err error) bool {
	var notFound *services.NotFoundError
	return repoerr.IsNotFound(err) ||
		errors.Is(err, repository.ErrNotFound) ||
		errors.As(err, &notFound)
}

func isValidationOrConflictMessage(errMsg string) bool {
	return strings.Contains(errMsg, "already exists") ||
		strings.Contains(errMsg, "validation failed") ||
		strings.Contains(errMsg, "cannot be empty") ||
		strings.Contains(errMsg, "invalid transition") ||
		strings.Contains(errMsg, "cannot start") ||
		strings.Contains(errMsg, "cannot complete")
}

func entityListCommand(entityType string) (cmdName, pluralLabel string) {
	switch entityType {
	case "tech_debt":
		return "td", "tech debt items"
	case "change", "change_card":
		return "change", "change cards"
	default:
		return entityType, entityType + "s"
	}
}

func emitNotFoundError(entityType, key string) {
	displayType := entityType
	if entityType != "" {
		displayType = displayEntityTypeName(entityType)
	}
	cli.Error(fmt.Sprintf("%s not found: %s", displayType, key))
	if !cli.GlobalConfig.JSON && entityType != "" {
		cmdName, plural := entityListCommand(entityType)
		cli.Info(fmt.Sprintf("Use 'shark %s list' to see available %s", cmdName, plural))
	}
}

// classifyCommandError maps errors from formerly unconditional not-found
// handlers onto typed *cli.ExitError values without ever calling os.Exit.
//
// Precedence (CONTRACT-F01-002):
//  0. Already-classified *cli.ExitError is returned unchanged with zero output.
//  1. Database, timeout, or cancellation errors -> exit 2.
//  2. Genuine not-found sentinels/types ONLY (no wrapped-text matching) -> exit 1.
//  3. Validation or conflict messages -> exit 3.
//  4. Default system/unknown error -> exit 2.
func classifyCommandError(err error, entityType, key string) error {
	return classifyError(err, entityType, key, false)
}

// handleServiceError translates service errors into user-friendly CLI messages
// and returned *cli.ExitError values without calling os.Exit.
//
// Unlike classifyCommandError, it keeps the legacy "not found"/"does not exist"
// text fallback strictly for leaf errors with errors.Unwrap(err) == nil so
// service-wrapped unmarked DB failures always exit 2.
func handleServiceError(err error, entityType, key string) error {
	return classifyError(err, entityType, key, true)
}

func classifyError(err error, entityType, key string, allowLeafTextNotFound bool) error {
	if err == nil {
		return nil
	}
	var exitErr *cli.ExitError
	if errors.As(err, &exitErr) {
		return err
	}
	var fieldErr *cli.FieldNotFoundError
	if errors.As(err, &fieldErr) {
		return err
	}
	if isSystemOrTimeoutError(err) {
		cli.Error(fmt.Sprintf("Error: %v", err))
		return cli.NewSilentExitError(2, err)
	}
	if isNotFoundSentinel(err) {
		emitNotFoundError(entityType, key)
		return cli.NewSilentExitError(1, err)
	}
	if isLeafTextNotFound(err, allowLeafTextNotFound) {
		emitNotFoundError(entityType, key)
		return cli.NewSilentExitError(1, err)
	}
	if isValidationOrConflictMessage(err.Error()) {
		cli.Error(fmt.Sprintf("Error: %v", err))
		return cli.NewSilentExitError(3, err)
	}
	cli.Error(fmt.Sprintf("Error: %v", err))
	if cli.GlobalConfig.Verbose {
		slog.Debug("Error details", "error", err)
	}
	return cli.NewSilentExitError(2, err)
}

func isLeafTextNotFound(err error, allowLeafTextNotFound bool) bool {
	if !allowLeafTextNotFound || errors.Unwrap(err) != nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "not found") || strings.Contains(msg, "does not exist")
}
