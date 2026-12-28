package cli

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/projectroot"
	"github.com/jwwelbor/shark-task-manager/internal/templates"
	"github.com/pterm/pterm"
	"github.com/spf13/viper"
)

func applyTemplateConfig(cfgPath string, loadedCfg *config.Config) {
	templateDir := ""
	sharkDataPath := config.DefaultSharkDataPath

	if loadedCfg != nil {
		templateDir = loadedCfg.GetTemplateDirectory()
		sharkDataPath = loadedCfg.GetSharkDataPath()
	}

	if cfgPath != "" {
		if workflows, err := config.LoadMultiLevelWorkflow(cfgPath); err == nil && workflows != nil &&
			workflows.TemplateDirectory != nil && *workflows.TemplateDirectory != "" {
			templateDir = *workflows.TemplateDirectory
		}
	}

	templates.SetConfiguredTemplateDir(templateDir)
	templates.SetConfiguredSharkDataPath(sharkDataPath)
}

// FindProjectRoot walks up the directory tree from the current working directory
// to find the project root. See findProjectRootFrom for the search algorithm.
//
// Delegates to internal/projectroot, which holds the actual walk logic so
// that internal/integration (a leaf package internal/services calls into
// directly per T-E34-F08-008) can resolve the project root without
// importing internal/cli — internal/cli imports internal/services, so that
// import would create a cycle. Signature and behavior are unchanged.
func FindProjectRoot() (string, error) {
	return projectroot.FindProjectRoot()
}

// findProjectRootFrom is this package's test seam, delegating to
// internal/projectroot.FindProjectRootFrom. See that function's doc comment
// for the search algorithm and the ceiling parameter's purpose.
func findProjectRootFrom(startDir, ceiling string) (string, error) {
	return projectroot.FindProjectRootFrom(startDir, ceiling)
}

// GetConfigPath returns the absolute path to .sharkconfig.json.
// It respects the --config flag if set, otherwise finds the project root
// and returns the config file path in that directory.
//
// This function ensures that config file discovery works consistently
// from any subdirectory within the project.
//
// Returns:
//   - Absolute path to .sharkconfig.json
//   - Error if project root cannot be determined
func GetConfigPath() (string, error) {
	// If explicit config path was provided via --config flag, use it
	if GlobalConfig.ConfigFile != "" {
		return GlobalConfig.ConfigFile, nil
	}

	// Find project root
	projectRoot, err := FindProjectRoot()
	if err != nil {
		return "", fmt.Errorf("failed to find project root: %w", err)
	}

	// Return config path in project root
	return filepath.Join(projectRoot, ".sharkconfig.json"), nil
}

// GetConfig loads and returns the project configuration from .sharkconfig.json.
// Returns nil and an error if the config path cannot be determined or the file
// cannot be read; callers should treat nil as "use defaults".
func GetConfig() (*config.Config, error) {
	configPath, err := GetConfigPath()
	if err != nil {
		return nil, err
	}
	return config.NewManager(configPath).Load()
}

// initConfig reads in config file and ENV variables if set
func initConfig() error {
	// Find project root (unless explicit config path was given)
	if GlobalConfig.ConfigFile == "" {
		projectRoot, err := FindProjectRoot()
		if err != nil {
			return fmt.Errorf("failed to find project root: %w", err)
		}

		if GlobalConfig.Verbose {
			pterm.Debug.Printf("Project root: %s\n", projectRoot)
		}

		// Look for config in project root
		viper.AddConfigPath(projectRoot)
		viper.SetConfigType("json")
		viper.SetConfigName(".sharkconfig")

		// If DBPath is still the default relative path, make it relative to project root
		if GlobalConfig.DBPath == "shark-tasks.db" {
			GlobalConfig.DBPath = filepath.Join(projectRoot, "shark-tasks.db")
		}
	} else {
		// Use config file from the flag
		viper.SetConfigFile(GlobalConfig.ConfigFile)
	}

	// Read environment variables with PM_ prefix
	viper.SetEnvPrefix("PM")
	viper.AutomaticEnv()

	// Try to read config file (don't error if it doesn't exist)
	if err := viper.ReadInConfig(); err != nil {
		if _, ok := err.(viper.ConfigFileNotFoundError); !ok {
			// Config file was found but another error occurred
			return fmt.Errorf("error reading config file: %w", err)
		}
		// Config file not found; using defaults and flags
	} else if GlobalConfig.Verbose {
		pterm.Debug.Printf("Using config file: %s\n", viper.ConfigFileUsed())
	}

	// Update GlobalConfig from viper
	GlobalConfig.JSON = viper.GetBool("json")
	GlobalConfig.NoColor = viper.GetBool("no-color")
	GlobalConfig.Verbose = viper.GetBool("verbose")

	// Check SHARK_OUTPUT environment variable for session-wide JSON mode
	applySharkOutputEnv()

	// --field implies JSON mode
	if GlobalConfig.Field != "" {
		GlobalConfig.JSON = true
	}

	// Only override DBPath from viper if it was explicitly set (not default)
	if viper.IsSet("db") {
		GlobalConfig.DBPath = viper.GetString("db")
	}

	return nil
}

// applySharkOutputEnv checks the SHARK_OUTPUT environment variable.
// If SHARK_OUTPUT=json (case-sensitive, lowercase only), it enables JSON output
// unless the --json flag was already set.
func applySharkOutputEnv() {
	if !GlobalConfig.JSON {
		if os.Getenv("SHARK_OUTPUT") == "json" {
			GlobalConfig.JSON = true
		}
	}
}
