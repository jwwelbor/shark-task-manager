package contracts

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// b106WriteWorker wraps fake Claude output in the provider envelope only when
// the real dispatcher requests JSON. Text-mode workers and failures stay raw.
func b106WriteWorker(t *testing.T, path, script string) {
	t.Helper()
	if filepath.Base(path) != "claude" {
		require.NoError(t, os.WriteFile(path, []byte(script), 0o700))
		return
	}
	body := strings.TrimPrefix(script, "#!/bin/sh\n")
	wrapper := `#!/bin/sh
mode=text
previous=
for arg in "$@"; do
  if [ "$previous" = --output-format ]; then mode=$arg; fi
  previous=$arg
done
output=$(mktemp)
trap 'rm -f "$output"' EXIT
set +e
(
` + body + `
) > "$output"
status=$?
if [ "$status" -eq 0 ] && [ "$mode" = json ]; then
  python3 -c 'import json,sys; sys.stdout.write(json.dumps({"type":"result","subtype":"success","is_error":False,"result":sys.stdin.read()}))' < "$output"
  status=$?
else
  cat "$output"
fi
exit "$status"
`
	require.NoError(t, os.WriteFile(path, []byte(wrapper), 0o700))
}

func TestB106FakeWorkerHonorsClaudeTransportMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake worker uses a POSIX shell")
	}
	path := filepath.Join(t.TempDir(), "claude")
	want := "quoted \"value\"\nsecond line\n"
	b106WriteWorker(t, path, "#!/bin/sh\nprintf '%s' \"$B106_REPLY\"\n")
	t.Setenv("B106_REPLY", want)
	text, err := exec.Command(path, "--output-format", "text").Output()
	require.NoError(t, err)
	require.Equal(t, want, string(text))
	encoded, err := exec.Command(path, "--output-format", "json").Output()
	require.NoError(t, err)
	var envelope struct {
		Type    string `json:"type"`
		Subtype string `json:"subtype"`
		Result  string `json:"result"`
		IsError bool   `json:"is_error"`
	}
	require.NoError(t, json.Unmarshal(encoded, &envelope))
	require.Equal(t, "result", envelope.Type)
	require.Equal(t, "success", envelope.Subtype)
	require.False(t, envelope.IsError)
	require.Equal(t, want, envelope.Result)
	b106WriteWorker(t, path, "#!/bin/sh\nprintf 'failed output'\nexit 7\n")
	failed, err := exec.Command(path, "--output-format", "json").Output()
	var exit *exec.ExitError
	require.ErrorAs(t, err, &exit)
	require.Equal(t, 7, exit.ExitCode())
	require.Equal(t, "failed output", string(failed))
}
