package runner

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// resolveCaptureSkill honors the already-loaded Rider skill location; it does
// not discover installations in the source repository or shell PATH.
func resolveCaptureSkill(ctx context.Context, skillDir string) (string, error) {
	if !filepath.IsAbs(skillDir) {
		return "", fmt.Errorf("DEEP_REVIEW_SKILL_DIR must identify the loaded skill")
	}
	resolved, err := filepath.EvalSymlinks(skillDir)
	if err != nil {
		return "", fmt.Errorf("deep review skill unavailable: %w", err)
	}
	script := filepath.Join(resolved, "scripts", "resolve_skill_dir.sh")
	cmd := exec.CommandContext(ctx, "/bin/bash", script)
	for _, item := range os.Environ() {
		if !strings.HasPrefix(item, "DEEP_REVIEW_SKILL_DIR=") {
			cmd.Env = append(cmd.Env, item)
		}
	}
	cmd.Env = append(cmd.Env, "DEEP_REVIEW_SKILL_DIR="+resolved)
	output, err := cmd.Output()
	if err != nil || strings.TrimSpace(string(output)) != resolved {
		return "", fmt.Errorf("deep review skill installation is incomplete")
	}
	return resolved, nil
}
