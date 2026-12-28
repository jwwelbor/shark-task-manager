package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/templates"
	"github.com/pterm/pterm"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

// Config holds the global CLI configuration
type Config struct {
	JSON       bool
	NoColor    bool
	Verbose    bool
	ConfigFile string
	DBPath     string
	Field      string
}

// GlobalConfig is the shared configuration instance
var GlobalConfig = &Config{}

// lastCmdName stores the Cobra command path of the most recently started command.
// Set in PersistentPreRunE and consumed by Execute() for error-path metric recording.
var lastCmdName string

// RootCmd represents the base command when called without any subcommands
var RootCmd = &cobra.Command{
	Use:   "shark",
	Short: "Shark Task Manager - Task management CLI for AI-driven development",
	Long: `Shark is a command-line task management tool for AI Agents.

Examples:
  shark list E07                      List features in an epic
  shark get E07-F01-001               View task details
  shark create feature E07 "new feature" --description="important feature"
  shark update E07-F02 --filename="docs/plan/E07-important-epic/F02-new-feature/specs.md"
  shark status advance T-E07-F01-001  Advance to the next status in the workflow`,
	Version: "dev", // Will be set by SetVersion() from build-time injection
	PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
		// Initialize configuration
		if err := initConfig(); err != nil {
			return fmt.Errorf("failed to initialize config: %w", err)
		}

		// Load config once for template directory and observability
		cfgPath, cfgErr := GetConfigPath()
		var loadedCfg *config.Config
		if cfgErr == nil {
			mgr := config.NewManager(cfgPath)
			loadedCfg, _ = mgr.Load()
		}
		applyTemplateConfig(cfgPath, loadedCfg)
		templates.ResetOrchestratorEngine()

		// Initialize observability (non-fatal on error)
		var obsCfg config.ObservabilityConfig
		if loadedCfg != nil {
			obsCfg = loadedCfg.GetObservability()
		}
		if err := InitObservability(obsCfg); err != nil {
			// Log warning to stderr -- observability failure must not abort CLI commands
			slog.Warn("observability init failed", "error", err)
		}

		// Initialize command metrics (captures start time for duration tracking)
		InitCommandMetrics()

		// Record the command path so Execute() can use it on the error path.
		// PersistentPostRunE only runs on success, so Execute() must handle errors.
		lastCmdName = cmd.CommandPath()

		// Disable color output if requested
		if GlobalConfig.NoColor {
			pterm.DisableColor()
		}

		// Set verbose logging if requested
		if GlobalConfig.Verbose {
			pterm.EnableDebugMessages()
		}

		return nil
	},
	PersistentPostRunE: func(cmd *cobra.Command, args []string) error {
		// Record command metrics BEFORE shutdown (metrics need active provider)
		RecordCommandMetrics(cmd.Context(), cmd.CommandPath(), nil)

		// Shutdown observability first (flushes spans/metrics before DB close)
		if err := ShutdownObservability(); err != nil {
			if GlobalConfig.Verbose {
				slog.Warn("observability shutdown failed", "error", err)
			}
		}

		// Close database connection if it was opened
		if err := CloseDB(); err != nil {
			// Log warning but don't fail - cleanup errors shouldn't break exit
			if GlobalConfig.Verbose {
				pterm.Warning.Printf("Failed to close database: %v\n", err)
			}
		}
		return nil
	},
}

// SetVersion sets the version string from build-time injection
func SetVersion(version string) {
	RootCmd.Version = version
}

// Execute adds all child commands to the root command and sets flags appropriately.
// When a command's RunE returns an error, Cobra skips PersistentPostRunE, so metrics
// and cleanup (observability shutdown, DB close) would be silently skipped. Execute()
// intercepts the error, records it in command metrics, and runs cleanup before returning.
func Execute() error {
	err := executeRootCmd()
	if err != nil {
		// PersistentPostRunE was skipped because RunE returned an error.
		// Record metrics with the actual error so the errors counter is incremented.
		ctx := RootCmd.Context()
		if ctx == nil {
			ctx = context.Background()
		}
		RecordCommandMetrics(ctx, lastCmdName, err)

		// Flush observability spans/metrics before process exit.
		if shutdownErr := ShutdownObservability(); shutdownErr != nil {
			if GlobalConfig.Verbose {
				slog.Warn("observability shutdown failed", "error", shutdownErr)
			}
		}

		// Close database connection if it was opened.
		if closeErr := CloseDB(); closeErr != nil {
			if GlobalConfig.Verbose {
				pterm.Warning.Printf("Failed to close database: %v\n", closeErr)
			}
		}
	}
	return err
}

// executeRootCmd runs RootCmd, turning a database-init panic into a returned
// error so that Execute() runs its cleanup and main() can report it.
func executeRootCmd() (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = DBInitPanicError(r)
		}
	}()
	return RootCmd.Execute()
}

func init() {
	// Disable alphabetical sorting so commands appear in registration order
	cobra.EnableCommandSorting = false

	// Define command groups for better organization in help output
	RootCmd.AddGroup(
		&cobra.Group{
			ID:    "inspect",
			Title: "Inspect:",
		},
		&cobra.Group{
			ID:    "manage",
			Title: "Manage:",
		},
		&cobra.Group{
			ID:    "advanced",
			Title: "Advanced:",
		},
	)

	// Set the completion command to the advanced group
	RootCmd.SetCompletionCommandGroupID("advanced")

	// Put the help command in the advanced group and hide it from top-level help.
	// Users can still use --help on any command.
	RootCmd.SetHelpCommandGroupID("advanced")
	RootCmd.InitDefaultHelpCmd()
	for _, cmd := range RootCmd.Commands() {
		if cmd.Name() == "help" {
			cmd.Hidden = true
			break
		}
	}

	// Customize usage template to show [--help] and add note
	RootCmd.SetUsageTemplate(rootUsageTemplate)

	// Silence Cobra's default error and usage printing so we handle errors ourselves
	RootCmd.SilenceErrors = true
	RootCmd.SilenceUsage = true

	// Customize the help flag description
	RootCmd.Flags().BoolP("help", "h", false, "help for shark or shark commands")

	registerGlobalFlags()
	bindGlobalFlags()
}

// registerGlobalFlags declares the persistent flags available to all commands.
func registerGlobalFlags() {
	// Global flags available to all commands
	RootCmd.PersistentFlags().BoolVar(&GlobalConfig.JSON, "json", false, "Output in JSON format (machine-readable)")
	RootCmd.PersistentFlags().BoolVar(&GlobalConfig.NoColor, "no-color", false, "Disable colored output")
	RootCmd.PersistentFlags().BoolVarP(&GlobalConfig.Verbose, "verbose", "v", false, "Enable verbose/debug output")
	RootCmd.PersistentFlags().StringVar(&GlobalConfig.ConfigFile, "config", "", "Config file path (default: .sharkconfig.json)")
	RootCmd.PersistentFlags().StringVar(&GlobalConfig.DBPath, "db", "shark-tasks.db", "Database file path")
	RootCmd.PersistentFlags().StringVar(&GlobalConfig.Field, "field", "", "Extract a single field from JSON output (e.g., --field status)")
}

// bindGlobalFlags binds flags to viper for config file support.
func bindGlobalFlags() {
	for _, name := range []string{"json", "no-color", "verbose", "db"} {
		if err := viper.BindPFlag(name, RootCmd.PersistentFlags().Lookup(name)); err != nil {
			panic(err)
		}
	}
}

// OutputJSON outputs data in JSON format. If --field is set, it extracts
// and prints only the specified field value. CLIError values bypass field
// extraction and are always output as full JSON.
func OutputJSON(data interface{}) error {
	// CLIError bypass: always output full struct
	if _, ok := data.(*CLIError); ok {
		return outputJSONRaw(data)
	}
	if _, ok := data.(CLIError); ok {
		return outputJSONRaw(data)
	}

	// If --field is set, extract and print the field
	if GlobalConfig.Field != "" {
		return OutputField(data, GlobalConfig.Field)
	}

	return outputJSONRaw(data)
}

// outputJSONRaw outputs data as indented JSON to stdout.
func outputJSONRaw(data interface{}) error {
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")
	return encoder.Encode(data)
}

// OutputTable outputs data as a formatted table (for humans)
// This will be expanded in Phase 2 with Rich table formatting
func OutputTable(headers []string, rows [][]string) {
	if len(rows) == 0 {
		pterm.Info.Println("No results found")
		return
	}

	// Convert to pterm table format
	tableData := pterm.TableData{headers}
	for _, row := range rows {
		tableData = append(tableData, row)
	}

	if err := pterm.DefaultTable.WithHasHeader().WithData(tableData).Render(); err != nil {
		slog.Error("Failed to render table", "error", err)
	}
}

// Success prints a success message
func Success(message string) {
	if !GlobalConfig.NoColor {
		pterm.Success.Println(message)
	} else {
		fmt.Println("✓", message)
	}
}

// Error prints an error message. In JSON mode, it outputs a structured
// CLIError JSON object to stdout. In human mode, it prints to stderr.
func Error(message string) {
	if GlobalConfig.JSON {
		ErrorJSON(CLIError{
			Code:    ErrCodeCommandError,
			Message: message,
		})
		return
	}
	if !GlobalConfig.NoColor {
		pterm.Error.Println(message)
	} else {
		fmt.Fprintln(os.Stderr, "✗", message)
	}
}

// Warning prints a warning message
func Warning(message string) {
	if !GlobalConfig.NoColor {
		pterm.Warning.Println(message)
	} else {
		fmt.Println("⚠", message)
	}
}

// Info prints an info message. Accepts a format string and optional arguments
// (like fmt.Sprintf). If no args are provided, the message is printed as-is.
func Info(msg string, args ...interface{}) {
	if len(args) > 0 {
		msg = fmt.Sprintf(msg, args...)
	}
	if !GlobalConfig.NoColor {
		pterm.Info.Println(msg)
	} else {
		fmt.Println("ℹ", msg)
	}
}

// Title prints a section title
func Title(message string) {
	if !GlobalConfig.NoColor {
		pterm.DefaultHeader.WithFullWidth().Println(message)
	} else {
		fmt.Println("===", message, "===")
	}
}

// Color constants for manual formatting
const (
	ColorReset      = "\033[0m"
	ColorRed        = "\033[31m"
	ColorGreen      = "\033[32m"
	ColorYellow     = "\033[33m"
	ColorBlue       = "\033[34m"
	ColorMagenta    = "\033[35m"
	ColorCyan       = "\033[36m"
	ColorBrightBlue = "\033[94m"
)

// GetDBPath returns the database file path, ensuring parent directory exists
// The path is already resolved to the project root by initConfig()
//
// Deprecated for general use: Commands should use GetDB() instead for database access.
// This function is maintained only for backup utilities that need the physical file path
// to copy the database file. New code should use GetDB() for all database operations.
func GetDBPath() (string, error) {
	dbPath := GlobalConfig.DBPath

	// If still relative (user explicitly set a relative path), make it absolute from cwd
	if !filepath.IsAbs(dbPath) {
		wd, err := os.Getwd()
		if err != nil {
			return "", fmt.Errorf("failed to get working directory: %w", err)
		}
		dbPath = filepath.Join(wd, dbPath)
	}

	// Ensure parent directory exists
	dir := filepath.Dir(dbPath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", fmt.Errorf("failed to create database directory: %w", err)
	}

	return dbPath, nil
}
