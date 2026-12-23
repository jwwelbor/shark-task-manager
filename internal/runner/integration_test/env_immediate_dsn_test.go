package integration_test

import (
	"context"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/db"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEnvHandlesAcquireImmediateWriteLock(t *testing.T) {
	t.Run("NewEnv", func(t *testing.T) {
		env := NewEnv(t)
		t.Cleanup(env.Cleanup)
		assertEnvUsesImmediateLock(t, env)
	})

	t.Run("NewZeroConfigEnv", func(t *testing.T) {
		env := NewZeroConfigEnv(t)
		t.Cleanup(env.Cleanup)
		assertEnvUsesImmediateLock(t, env)
	})
}

func assertEnvUsesImmediateLock(t *testing.T, env *Env) {
	t.Helper()
	ctx := context.Background()

	dbB, err := db.InitImmediateDB(env.DBPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = dbB.Close() })
	dbB.SetMaxOpenConns(1)
	_, err = dbB.ExecContext(ctx, "PRAGMA busy_timeout = 10;")
	require.NoError(t, err)

	txA, err := env.DB.DB.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = txA.Rollback() }()

	txB, err := dbB.BeginTx(ctx, nil)
	if txB != nil {
		_ = txB.Rollback()
	}
	require.Error(t, err)
	assert.Contains(t, strings.ToUpper(err.Error()), "BUSY")
}
