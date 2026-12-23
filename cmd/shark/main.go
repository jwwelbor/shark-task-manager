package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	_ "github.com/jwwelbor/shark-task-manager/internal/cli/commands" // Import command packages for side effects
	"github.com/jwwelbor/shark-task-manager/internal/repository/repoerr"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

// Build-time variables set via -ldflags
var (
	Version   = "dev"
	BuildDate = ""
	GitCommit = ""
)

// extractExitCode inspects err for a leading "exit code N: " prefix and for
// repository database failures. When either classification is found, it
// returns the mapped exit code; otherwise it returns the provided fallback.
//
// The prefix format is "exit code <N>: <original error>" where N is a decimal
// integer. This convention is used to thread the correct exit code through the
// cobra RunE chain without requiring every handler to call os.Exit directly.
//
// Spec reference: T-E28-F04-013 FR-3, REQ-F-016.
func extractExitCode(err error, fallback int) int {
	if err == nil {
		return 0
	}
	if repoerr.IsDatabaseFailure(err) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return 2
	}
	var exitErr *cli.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.Code
	}
	var notFound *services.NotFoundError
	if errors.As(err, &notFound) || repoerr.IsNotFound(err) {
		return 1
	}
	return parseExitCodePrefix(err.Error(), fallback)
}

func parseExitCodePrefix(msg string, fallback int) int {
	const prefix = "exit code "
	if !strings.HasPrefix(msg, prefix) {
		return fallback
	}
	rest := msg[len(prefix):]
	colonIdx := strings.Index(rest, ":")
	if colonIdx < 0 {
		return fallback
	}
	n, parseErr := strconv.Atoi(strings.TrimSpace(rest[:colonIdx]))
	if parseErr != nil {
		return fallback
	}
	return n
}

func buildVersionString() string {
	version := Version
	if version == "dev" && (BuildDate != "" || GitCommit != "") {
		version = "dev"
		if GitCommit != "" {
			version += fmt.Sprintf(" (%s)", GitCommit)
		}
		if BuildDate != "" {
			version += fmt.Sprintf(" built %s", BuildDate)
		}
	}
	return version
}

func handleExecuteError(err error) int {
	var fieldErr *cli.FieldNotFoundError
	if errors.As(err, &fieldErr) {
		if cli.GlobalConfig.JSON {
			cli.ErrorJSON(cli.CLIError{
				Code:    cli.ErrCodeNotFound,
				Message: fieldErr.Error(),
			})
		} else {
			fmt.Fprintln(os.Stderr, "Error:", fieldErr.Error())
		}
		return 4
	}

	exitCode := extractExitCode(err, 1)
	var exitErr *cli.ExitError
	if errors.As(err, &exitErr) && exitErr.Silent {
		return exitCode
	}
	if !cli.GlobalConfig.JSON {
		fmt.Fprintln(os.Stderr, "Error:", err)
		return exitCode
	}
	var blocked *services.QuestionBlockedError
	if errors.As(err, &blocked) {
		cli.ErrorJSON(cli.CLIError{
			Code:          cli.ErrCodeQuestionBlocked,
			Message:       blocked.Error(),
			Entity:        string(blocked.CandidateType),
			EntityKey:     blocked.CandidateKey,
			QuestionBlock: blocked.QuestionBlock,
		})
		return exitCode
	}
	cli.ErrorJSON(cli.CLIError{
		Code:    cli.ErrCodeCommandError,
		Message: err.Error(),
	})
	return exitCode
}

func runCLI() error {
	return cli.Execute()
}

func main() {
	cli.SetVersion(buildVersionString())

	if err := runCLI(); err != nil {
		os.Exit(handleExecuteError(err))
	}
}
