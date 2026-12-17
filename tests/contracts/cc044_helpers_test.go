package contracts

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func initCC044Baseline(t *testing.T, project string) string {
	t.Helper()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", project, "-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null"}, args...)...)
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, string(out))
		return strings.TrimSpace(string(out))
	}
	git("init", "-b", "main")
	git("config", "user.name", "Test")
	git("config", "user.email", "test@example.invalid")
	return commitFileCheckFixture(t, project, git)
}

func commitCC044Files(t *testing.T, project string, paths ...string) {
	t.Helper()
	for _, args := range [][]string{append([]string{"add", "--"}, paths...), {"-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null", "commit", "-m", "record project plan"}} {
		cmd := exec.Command("git", append([]string{"-C", project}, args...)...)
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, string(out))
	}
}
