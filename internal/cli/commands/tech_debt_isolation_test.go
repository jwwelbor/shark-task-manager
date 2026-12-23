package commands

import "testing"

func isolateTdTestEnv(t *testing.T) {
	t.Helper()
	t.Chdir(t.TempDir())
	for _, envVar := range []string{
		"SHARK_DB_BACKEND",
		"SHARK_DB_URL",
		"SHARK_DB_AUTH_TOKEN",
		"SHARK_AUTH_TOKEN_FILE",
		"TURSO_DATABASE_URL",
		"TURSO_AUTH_TOKEN",
		"WW_SHARK_DB_BACKEND",
		"WW_SHARK_DB_URL",
		"WW_SHARK_AUTH_TOKEN_FILE",
		"WW_SHARK_DB_AUTH_TOKEN",
	} {
		t.Setenv(envVar, "")
	}
}
