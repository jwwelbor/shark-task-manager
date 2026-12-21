package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestManagerLoad_ObservabilityOTLPInsecure(t *testing.T) {
	cases := []struct {
		name string
		body string
		want bool
	}{
		{
			name: "explicit true parsed",
			body: `{"observability":{"exporter":"otlp","otlp_endpoint":"otel.internal:4317","otlp_insecure":true}}`,
			want: true,
		},
		{
			name: "explicit false parsed",
			body: `{"observability":{"exporter":"otlp","otlp_endpoint":"otel.internal:4317","otlp_insecure":false}}`,
			want: false,
		},
		{
			name: "omitted defaults false",
			body: `{"observability":{"exporter":"otlp","otlp_endpoint":"otel.internal:4317"}}`,
			want: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfgPath := filepath.Join(t.TempDir(), ".sharkconfig.json")
			require.NoError(t, os.WriteFile(cfgPath, []byte(tc.body), 0o600))

			cfg, err := NewManager(cfgPath).Load()
			require.NoError(t, err)
			require.NotNil(t, cfg.Observability)
			require.Equal(t, tc.want, cfg.Observability.OTLPInsecure)
		})
	}
}
