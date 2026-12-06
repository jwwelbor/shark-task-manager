package commands

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"

	"github.com/jwwelbor/shark-task-manager/internal/filelength"
	"github.com/spf13/cobra"
)

const fileLengthCheckSchemaVersion = 1

type fileLengthCheckResponse struct {
	SchemaVersion         int                        `json:"schema_version"`
	Baseline              string                     `json:"baseline"`
	CandidateTree         string                     `json:"candidate_tree"`
	ChangedFiles          *int                       `json:"changed_files"`
	InventoryComplete     bool                       `json:"inventory_complete"`
	ChangedPathsHex       []string                   `json:"changed_paths_hex"`
	ChangedPathsTruncated bool                       `json:"changed_paths_truncated"`
	Passed                bool                       `json:"passed"`
	Reason                string                     `json:"reason"`
	Violation             *fileLengthViolationFields `json:"violation,omitempty"`
}

type fileLengthViolationFields struct {
	BaselineLines  int    `json:"baseline_lines"`
	CandidateLines int    `json:"candidate_lines"`
	Limit          int    `json:"limit"`
	PathHex        string `json:"path_hex"`
	PathTruncated  bool   `json:"path_truncated"`
}

func init() {
	adminCmd.AddCommand(&cobra.Command{
		Use:    "check-file-length-worktree <absolute-worktree-root> <baseline-commit>",
		Short:  "Check a worktree with the trusted baseline-relative file-length checker",
		Hidden: true,
		Args:   cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			result := checkFileLengthWorktree(cmd.Context(), args[0], args[1])
			return writeFileLengthCheckResponse(cmd.OutOrStdout(), result)
		},
	})
}

func checkFileLengthWorktree(ctx context.Context, root, baseline string) fileLengthCheckResponse {
	response := fileLengthCheckResponse{
		SchemaVersion:   fileLengthCheckSchemaVersion,
		Baseline:        "unavailable",
		CandidateTree:   "unavailable",
		ChangedPathsHex: []string{},
		Reason:          "local_check_unavailable",
	}
	if !filepath.IsAbs(root) {
		response.Reason = "invalid_input"
		return response
	}
	result, err := filelength.CheckWorktree(ctx, root, baseline)
	if result.Baseline != "" {
		response.Baseline = result.Baseline
	}
	if result.CandidateTree != "" {
		response.CandidateTree = result.CandidateTree
	}
	response.InventoryComplete = result.InventoryComplete
	if result.InventoryComplete {
		changed := result.ChangedFiles
		response.ChangedFiles = &changed
	}
	response.ChangedPathsHex, response.ChangedPathsTruncated = filelength.EncodedChangedPaths(result.ChangedPaths)
	if err == nil {
		response.Passed = true
		response.Reason = "passed"
		return response
	}
	var violation *filelength.LimitExceededError
	if errors.As(err, &violation) {
		response.Reason = "file_length_exceeded"
		pathHex, pathTruncated := filelength.EncodedViolationPath(violation.Path)
		response.Violation = &fileLengthViolationFields{
			BaselineLines: violation.BaselineLines, CandidateLines: violation.CandidateLines, Limit: violation.Limit,
			PathHex: pathHex, PathTruncated: pathTruncated,
		}
	}
	return response
}

func writeFileLengthCheckResponse(output io.Writer, response fileLengthCheckResponse) error {
	if err := json.NewEncoder(output).Encode(response); err != nil {
		return errors.New("write file-length check response")
	}
	return nil
}
