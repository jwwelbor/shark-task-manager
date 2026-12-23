package commands

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/stretchr/testify/require"
)

func installFakeCLIOnPATH(t *testing.T, names ...string) {
	t.Helper()
	fakeBin := t.TempDir()
	for _, name := range names {
		if runtime.GOOS == "windows" {
			require.NoError(t, os.WriteFile(filepath.Join(fakeBin, name+".exe"), nil, 0o600))
		} else {
			require.NoError(t, os.WriteFile(filepath.Join(fakeBin, name), []byte("#!/bin/sh\nexit 0\n"), 0o700))
		}
	}
	t.Setenv("PATH", fakeBin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestPreflightRunnableActionRoute_RedactsCredentialEffort(t *testing.T) {
	installFakeCLIOnPATH(t, "claude", "codex")
	dispatchers := map[string]runner.AgentDispatcher{
		"anthropic": runner.NewClaudeDispatcher(),
		"openai":    runner.NewCodexDispatcher(),
	}

	t.Run("accepts valid and normalized effort values", func(t *testing.T) {
		assertValidPreflightEfforts(t, dispatchers)
	})
	t.Run("rejects invalid effort value", func(t *testing.T) {
		assertInvalidPreflightEffort(t, dispatchers)
	})
	t.Run("rejects credential-bearing invalid effort without leaking secret", func(t *testing.T) {
		assertRedactedCredentialEfforts(t, dispatchers)
	})
	t.Run("rejects raw NUL byte in effort", func(t *testing.T) {
		assertNULPreflightEffort(t, dispatchers)
	})
}

func assertValidPreflightEfforts(t *testing.T, dispatchers map[string]runner.AgentDispatcher) {
	t.Helper()
	for _, effort := range []string{"", "low", "medium", "high", "xhigh", " HIGH "} {
		for provider := range dispatchers {
			action := &config.OrchestratorAction{Provider: provider, Model: "test-model", Effort: effort}
			require.NoError(t, preflightRunnableActionRoute(action, dispatchers))
		}
	}
}

func assertInvalidPreflightEffort(t *testing.T, dispatchers map[string]runner.AgentDispatcher) {
	t.Helper()
	for provider := range dispatchers {
		action := &config.OrchestratorAction{Provider: provider, Model: "test-model", Effort: "extreme"}
		err := preflightRunnableActionRoute(action, dispatchers)
		require.Error(t, err)
		require.Contains(t, err.Error(), "invalid effort")
	}
}

func assertRedactedCredentialEfforts(t *testing.T, dispatchers map[string]runner.AgentDispatcher) {
	t.Helper()
	cases := []struct {
		name   string
		effort string
		secret string
	}{
		{name: "password assignment", effort: "password=secret123", secret: "secret123"},
		{name: "bearer token", effort: "bearer tok_xyz", secret: "tok_xyz"},
		{name: "tab-separated bearer token", effort: "bearer\ttok_tab_secret99", secret: "tok_tab_secret99"},
		{name: "colon bearer token", effort: "bearer:SEKRIT_COLON", secret: "SEKRIT_COLON"},
		{name: "colon-space bearer token", effort: "bearer: SEKRIT_COLON_SP", secret: "SEKRIT_COLON_SP"},
		{name: "equals bearer token", effort: "bearer=SEKRIT_EQ", secret: "SEKRIT_EQ"},
		{name: "password comma tail", effort: "password=abc,SEKRIT_COMMA", secret: "SEKRIT_COMMA"},
		{name: "password space tail", effort: "password=abc SEKRIT_SPACE", secret: "SEKRIT_SPACE"},
		{name: "quoted password space", effort: `password="abc SEKRIT_QUOTED"`, secret: "SEKRIT_QUOTED"},
		{name: "client_secret assignment", effort: "client_secret=SEKRIT_CLIENT", secret: "SEKRIT_CLIENT"},
		{name: "auth_token assignment", effort: "auth_token=SEKRIT_AUTH", secret: "SEKRIT_AUTH"},
		{name: "space password", effort: "password SEKRIT_BARE_PW", secret: "SEKRIT_BARE_PW"},
		{name: "api key assignment", effort: "api_key=abc123", secret: "abc123"},
		{name: "bare unlabelled secret", effort: "SEKRIT_UNLABELLED_VALUE", secret: "SEKRIT_UNLABELLED_VALUE"},
	}
	for _, tc := range cases {
		for provider := range dispatchers {
			t.Run(provider+"/"+tc.name, func(t *testing.T) {
				action := &config.OrchestratorAction{Provider: provider, Model: "test-model", Effort: tc.effort}
				err := preflightRunnableActionRoute(action, dispatchers)
				require.Error(t, err)
				require.NotContains(t, err.Error(), tc.secret)
				require.Contains(t, err.Error(), "<redacted>")
			})
		}
	}
}

func assertNULPreflightEffort(t *testing.T, dispatchers map[string]runner.AgentDispatcher) {
	t.Helper()
	for provider := range dispatchers {
		action := &config.OrchestratorAction{Provider: provider, Model: "test-model", Effort: "high\x00"}
		err := preflightRunnableActionRoute(action, dispatchers)
		require.Error(t, err)
		require.Contains(t, err.Error(), "NUL")
	}
}
