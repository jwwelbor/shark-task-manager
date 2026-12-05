package sharkdata

import (
	"path"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func TestB100ShippedParkingStepsPause(t *testing.T) {
	entries, err := embeddedFS.ReadDir("default_data/workflow")
	require.NoError(t, err)
	parkingCount := 0
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".yaml") {
			continue
		}
		data, err := embeddedFS.ReadFile(path.Join("default_data/workflow", entry.Name()))
		require.NoError(t, err)
		var workflow struct {
			Steps map[string]struct {
				Parking bool   `yaml:"parking"`
				Action  string `yaml:"action"`
			} `yaml:"steps"`
		}
		require.NoError(t, yaml.Unmarshal(data, &workflow), entry.Name())
		for status, step := range workflow.Steps {
			if step.Parking {
				parkingCount++
				require.Equal(t, "pause", step.Action, "%s: %s", entry.Name(), status)
			}
		}
	}
	require.Positive(t, parkingCount, "exercise the embedded parking steps")
}
