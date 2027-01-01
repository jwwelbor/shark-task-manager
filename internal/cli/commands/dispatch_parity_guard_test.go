package commands

// Guard for B153 and B154: a worker reply is read, and a lease is taken, the
// same way for every entity type, launcher and action. Entity types, actions
// and launchers are enumerated from their sources, so a new one is covered
// without editing the loops below.

import (
	"context"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/config/action"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

const parityReply = `{"kind":"final","recommended_outcome":"pass","evidence":[]}`

// declaredEntityTypes reads every EntityType constant from the models package.
func declaredEntityTypes(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob("../../models/*.go")
	require.NoError(t, err)
	var types []string
	for _, path := range files {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		require.NoError(t, err)
		ast.Inspect(file, func(n ast.Node) bool {
			spec, ok := n.(*ast.ValueSpec)
			if !ok {
				return true
			}
			if id, ok := spec.Type.(*ast.Ident); !ok || id.Name != "EntityType" {
				return true
			}
			for _, value := range spec.Values {
				if lit, ok := value.(*ast.BasicLit); ok {
					name, err := strconv.Unquote(lit.Value)
					require.NoError(t, err)
					types = append(types, name)
				}
			}
			return true
		})
	}
	require.Contains(t, types, "bug")
	require.Contains(t, types, "tech_debt")
	return types
}

// fakeLaunchers puts stand-ins for the three worker CLIs on PATH. Each one
// behaves like the real CLI for a worker that took more than one turn.
func fakeLaunchers(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fake worker CLIs are shell scripts")
	}
	dir := t.TempDir()
	write := func(name string, content []byte, mode os.FileMode) {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), content, mode))
	}
	marshal := func(v map[string]any) []byte {
		raw, err := json.Marshal(v)
		require.NoError(t, err)
		return raw
	}
	write("claude.json", marshal(map[string]any{"type": "result", "subtype": "success", "is_error": false, "result": parityReply}), 0o600)
	write("claude.txt", []byte("Waiting for the helper.\n"+parityReply), 0o600)
	write("agy.json", marshal(map[string]any{"status": "SUCCESS", "response": parityReply}), 0o600)
	write("codex.txt", []byte(parityReply), 0o600)
	write("claude", []byte(`#!/bin/sh
for a in "$@"; do [ "$prev" = "--output-format" ] && format=$a; prev=$a; done
if [ "$format" = json ]; then cat "`+dir+`/claude.json"; else cat "`+dir+`/claude.txt"; fi
`), 0o700)
	// codex streams its turns to stderr; a long review exceeds the capture bound.
	write("codex", []byte(`#!/bin/sh
head -c 400000 /dev/zero | tr '\0' x >&2
cat "`+dir+`/codex.txt"
`), 0o700)
	write("agy", []byte(`#!/bin/sh
cat "`+dir+`/agy.json"
`), 0o700)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestDispatchParity_ReplyIsReadAlikeForEveryEntityTypeAndLauncher(t *testing.T) {
	fakeLaunchers(t)
	for launcher, dispatcher := range defaultDispatchers() {
		commands := map[string]bool{}
		for _, entity := range declaredEntityTypes(t) {
			for _, contract := range []string{"", config.ResultContractLegacy, config.ResultContractGateResultV1} {
				name := launcher + "/" + entity + "/" + contract
				input := runner.DispatchInput{Instruction: "review", EntityType: entity, ResultContract: contract}
				command, err := dispatcher.BuildCommand(input)
				require.NoError(t, err, name)
				commands[command] = true
				result, err := dispatcher.Dispatch(context.Background(), input)
				if !assert.NoError(t, err, name) {
					continue
				}
				assert.Equal(t, parityReply, strings.TrimSpace(result.Reply()), name)
			}
		}
		assert.Len(t, commands, 1, "%s builds its command differently by entity type or contract", launcher)
	}
}

func TestDispatchParity_EveryDispatchingActionTakesALease(t *testing.T) {
	// A new action type must be classified here before it can ship.
	takesLease := map[string]bool{
		action.ActionSpawnAgent: true, action.ActionCheckOrResume: true,
		action.ActionAdvanceStatus: true, action.ActionCascade: true,
		action.ActionPause: false, action.ActionWaitForTriage: false, action.ActionArchive: false,
	}
	for _, name := range action.ValidActionTypes {
		want, classified := takesLease[name]
		require.True(t, classified, "action %q is not classified", name)
		if action.DispatchesWorker(name) {
			require.True(t, want, "action %q dispatches a worker", name)
		}
		for _, entity := range declaredEntityTypes(t) {
			if entity == string(models.EntityTypeQuestion) {
				continue // Question leases need a live responder; see run_lease_test.go.
			}
			claims := &mockRunClaimService{}
			withRunClaimSvcOverride(t, claims)
			lease, _, _, err := acquireRunLeaseForRunnableAction(context.Background(),
				fixedNextTransitioner{info: &services.NextStatusInfo{CurrentStatus: "working"}},
				&config.MockActionService{GetStatusActionFunc: func(context.Context, string) (*config.OrchestratorAction, error) {
					return &config.OrchestratorAction{Action: name}, nil
				}},
				nil, entity, "TD-001", false, services.HarnessIdentity{})
			require.NoError(t, err)
			assert.Equal(t, want, lease != nil, "lease for action %q on %s", name, entity)
			require.NoError(t, lease.Release("completed"))
		}
	}
}
