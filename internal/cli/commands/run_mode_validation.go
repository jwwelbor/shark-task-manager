package commands

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"
)

type runFlagState struct {
	dryRun             bool
	worktree           bool
	trackerLedgerEnv   bool
	reviewPreviewID    string
	resumeID           string
	validateResultPath string
	applyResultPath    string
	applyRunID         string
	parentTriageObs    string
	session            string
	candidatePathsFile string
	reviewUnitsFile    string
}

type runModeSpec struct {
	name, value string
	active      bool
}

func currentRunFlagState() runFlagState {
	return runFlagState{
		dryRun:             runDryRun,
		worktree:           runWorktree,
		trackerLedgerEnv:   runTrackerLedgerEnv,
		reviewPreviewID:    runReviewPreviewID,
		resumeID:           runResumeID,
		validateResultPath: runValidateResultPath,
		applyResultPath:    runApplyResultPath,
		applyRunID:         runApplyRunID,
		parentTriageObs:    runParentTriageObservationPath,
		session:            runSession,
		candidatePathsFile: runCandidatePathsFile,
		reviewUnitsFile:    runReviewUnitsFile,
	}
}

func bindRunModeFlags(cmd *cobra.Command, dst *runFlagState) {
	cmd.Flags().BoolVar(&dst.dryRun, "dry-run", false, "")
	cmd.Flags().BoolVar(&dst.worktree, "worktree", false, "")
	cmd.Flags().BoolVar(&dst.trackerLedgerEnv, "tracker-ledger-env", false, "")
	cmd.Flags().StringVar(&dst.reviewPreviewID, "review-preview", "", "")
	cmd.Flags().StringVar(&dst.resumeID, "resume-run", "", "")
	cmd.Flags().StringVar(&dst.validateResultPath, "validate-result", "", "")
	cmd.Flags().StringVar(&dst.applyResultPath, "apply-result", "", "")
	cmd.Flags().StringVar(&dst.applyRunID, "run-id", "", "")
	cmd.Flags().StringVar(&dst.parentTriageObs, "parent-triage-observation", "", "")
	cmd.Flags().StringVar(&dst.session, "session", "", "")
	cmd.Flags().StringVar(&dst.candidatePathsFile, "candidate-paths-file", "", "")
	cmd.Flags().StringVar(&dst.reviewUnitsFile, "review-units-file", "", "")
}

// validateRunModes prevents malformed or conflicting special operations,
// explicit capture options, dry-run combinations, and inapplicable companion
// flags from mutating state or falling through silently into ordinary runs.
func validateRunModes(cmd *cobra.Command) error {
	return validateRunModeState(cmd, currentRunFlagState())
}

func validateRunModeState(cmd *cobra.Command, st runFlagState) error {
	special := []runModeSpec{
		{"review-preview", st.reviewPreviewID, runStringFlagActive(cmd, "review-preview", st.reviewPreviewID)},
		{"resume-run", st.resumeID, runStringFlagActive(cmd, "resume-run", st.resumeID)},
		{"validate-result", st.validateResultPath, runStringFlagActive(cmd, "validate-result", st.validateResultPath)},
		{"apply-result", st.applyResultPath, runStringFlagActive(cmd, "apply-result", st.applyResultPath)},
		{"tracker-ledger-env", "enabled", st.trackerLedgerEnv},
	}
	specialActive, activeName := countActiveSpecialModes(special)
	if specialActive > 1 {
		return fmt.Errorf("conflicting run operation flags")
	}
	for _, mode := range special {
		if mode.active && strings.TrimSpace(mode.value) == "" {
			return fmt.Errorf("--%s requires a nonempty value", mode.name)
		}
	}
	if st.dryRun && activeName != "" {
		return fmt.Errorf("--dry-run cannot be combined with --%s", activeName)
	}
	if err := validateRunCaptureFlags(cmd, st, activeName); err != nil {
		return err
	}
	return validateRunCompanionFlags(cmd, st, special, activeName)
}

func countActiveSpecialModes(modes []runModeSpec) (int, string) {
	count := 0
	activeName := ""
	for _, m := range modes {
		if m.active {
			count++
			activeName = m.name
		}
	}
	return count, activeName
}

func validateRunCaptureFlags(cmd *cobra.Command, st runFlagState, activeSpecial string) error {
	captureFlags := []runModeSpec{
		{"candidate-paths-file", st.candidatePathsFile, runStringFlagActive(cmd, "candidate-paths-file", st.candidatePathsFile)},
		{"review-units-file", st.reviewUnitsFile, runStringFlagActive(cmd, "review-units-file", st.reviewUnitsFile)},
	}
	for _, f := range captureFlags {
		if !f.active {
			continue
		}
		if strings.TrimSpace(f.value) == "" {
			return fmt.Errorf("--%s requires a nonempty value", f.name)
		}
		if activeSpecial != "" {
			return fmt.Errorf("--%s cannot be combined with --%s", f.name, activeSpecial)
		}
		if st.dryRun {
			return fmt.Errorf("--%s cannot be combined with --dry-run", f.name)
		}
	}
	return nil
}

func validateRunCompanionFlags(cmd *cobra.Command, st runFlagState, special []runModeSpec, activeSpecial string) error {
	modeSet := make(map[string]bool, len(special))
	for _, m := range special {
		modeSet[m.name] = m.active
	}
	companions := []struct {
		name, value, allowedDesc string
		active, allowed          bool
	}{
		{"parent-triage-observation", st.parentTriageObs, "--apply-result",
			runStringFlagActive(cmd, "parent-triage-observation", st.parentTriageObs), modeSet["apply-result"]},
		{"run-id", st.applyRunID, "--apply-result or --tracker-ledger-env",
			runStringFlagActive(cmd, "run-id", st.applyRunID), modeSet["apply-result"] || modeSet["tracker-ledger-env"]},
		{"session", st.session, "--apply-result, --resume-run, or --validate-result",
			runStringFlagActive(cmd, "session", st.session), modeSet["apply-result"] || modeSet["resume-run"] || modeSet["validate-result"]},
	}
	for _, c := range companions {
		if err := validateCompanionFlag(c.name, c.value, c.allowedDesc, c.active, c.allowed); err != nil {
			return err
		}
	}
	if st.worktree && activeSpecial != "" {
		return fmt.Errorf("--worktree cannot be combined with --%s", activeSpecial)
	}
	return nil
}

func validateCompanionFlag(name, value, allowedDesc string, active, allowed bool) error {
	if !active {
		return nil
	}
	if strings.TrimSpace(value) == "" {
		return fmt.Errorf("--%s requires a nonempty value", name)
	}
	if !allowed {
		return fmt.Errorf("--%s requires %s", name, allowedDesc)
	}
	return nil
}

func runStringFlagActive(cmd *cobra.Command, name, value string) bool {
	return cmd.Flags().Changed(name) || value != ""
}
