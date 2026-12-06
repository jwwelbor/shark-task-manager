package runner

// TC-C21: identifying a candidate never starts a program that a submodule or
// embedded repository configures.

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// armPrograms configures every program Git could start in a repository. Each
// leaves a marker in markers when it runs.
func armPrograms(t *testing.T, repo, filter, markers string) {
	t.Helper()
	mark := func(name, then string) string {
		return fmt.Sprintf("sh -c 'echo ran >> %s; %s'", filepath.Join(markers, name), then)
	}
	if filter == "process" {
		reworkGit(t, repo, "config", "filter.mark.process", mark("process", "exit 1"))
	} else {
		reworkGit(t, repo, "config", "filter.mark.clean", mark("clean", "cat"))
	}
	reworkGit(t, repo, "config", "diff.mark.textconv", mark("textconv", "true"))
	reworkGit(t, repo, "config", "diff.external", mark("external", "true"))
	reworkGit(t, repo, "config", "core.fsmonitor", mark("fsmonitor", "true"))
	attributes := reworkGit(t, repo, "rev-parse", "--git-path", "info/attributes")
	if !filepath.IsAbs(attributes) {
		attributes = filepath.Join(repo, attributes)
	}
	require.NoError(t, os.MkdirAll(filepath.Dir(attributes), 0o755))
	require.NoError(t, os.WriteFile(attributes, []byte("* filter=mark diff=mark\n"), 0o644))
}

// rewriteSameSize changes a file's bytes but not its size after the index has
// recorded its old state.
func rewriteSameSize(t *testing.T, repo string) {
	t.Helper()
	path := filepath.Join(repo, "source.txt")
	stamp := func(day int) {
		at := time.Date(2001, 1, day, 0, 0, 0, 0, time.UTC)
		require.NoError(t, os.Chtimes(path, at, at))
	}
	stamp(1)
	reworkGit(t, repo, "update-index", "--refresh")
	reworkWrite(t, repo, "source.txt", "two\n")
	stamp(2)
}

func moveHead(t *testing.T, repo string) {
	t.Helper()
	reworkWrite(t, repo, "source.txt", "committed\n")
	reworkGit(t, repo, "commit", "-qam", "move")
}

var submoduleStates = map[string]func(t *testing.T, root, sub string){
	"dirty": func(t *testing.T, _, sub string) { reworkWrite(t, sub, "source.txt", "dirty bytes\n") },
	"same size rewrite": func(t *testing.T, _, sub string) {
		rewriteSameSize(t, sub)
	},
	"moved HEAD": func(t *testing.T, _, sub string) { moveHead(t, sub) },
	"staged gitlink": func(t *testing.T, root, sub string) {
		moveHead(t, sub)
		reworkGit(t, root, "add", "sm")
	},
	"staged gitlink and dirt": func(t *testing.T, root, sub string) {
		moveHead(t, sub)
		reworkGit(t, root, "add", "sm")
		reworkWrite(t, sub, "source.txt", "dirty bytes\n")
	},
	"dirty nested submodule": func(t *testing.T, _, sub string) {
		rewriteSameSize(t, filepath.Join(sub, "inner"))
	},
}

// assertNoProgramRan drives Run() over an armed checkout.
func assertNoProgramRan(t *testing.T, rig *reworkRig, markers string) {
	t.Helper()
	rig.script("development", "fail")

	result := rig.run()

	ran, err := os.ReadDir(markers)
	require.NoError(t, err)
	assert.Empty(t, ran, "programs ran")
	assertRepeatPauses(t, rig, result)
}

func TestB092_C21_SubmoduleProgramsNeverRun(t *testing.T) {
	isolateGit(t)
	for name, state := range submoduleStates {
		for _, filter := range []string{"clean", "process"} {
			t.Run(name+" "+filter, func(t *testing.T) {
				rig := newReworkRig(t, "task", "development")
				sub := addNestedSubmodule(t, rig.repo)
				state(t, rig.repo, sub)
				markers := t.TempDir()
				armPrograms(t, sub, filter, markers)
				armPrograms(t, filepath.Join(sub, "inner"), filter, markers)

				assertNoProgramRan(t, rig, markers)
			})
		}
	}
}

func TestB092_C21_NestedRepositoryProgramsNeverRun(t *testing.T) {
	isolateGit(t)
	for _, filter := range []string{"clean", "process"} {
		t.Run(filter, func(t *testing.T) {
			rig := newReworkRig(t, "task", "development")
			nested := nestedRepo(t, rig.repo, "nested")
			rewriteSameSize(t, nested)
			markers := t.TempDir()
			armPrograms(t, nested, filter, markers)

			assertNoProgramRan(t, rig, markers)
		})
	}
}
