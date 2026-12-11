package workercontrol

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestTC003DecodeRejectsEquivalentMemberSpellings(t *testing.T) {
	for name, extra := range map[string]string{
		"outer member": `"Gate_Result":{"schema_version":1,"summary":"s"}`,
		"escaped":      `"gate\u005fresult":null`,
		"kelvin":       `"` + "K" + `ind":"final"`,
		"nested":       `"evidence":[{"kind":"a","Kind":"b"}]`,
	} {
		t.Run(name, func(t *testing.T) {
			data := `{"kind":"final","recommended_outcome":"fail","gate_result":{"schema_version":1,"summary":"s"},` + extra + `}`
			_, err := Decode([]byte(data))
			var invalid *ValidationError
			require.ErrorAs(t, err, &invalid)
			require.Equal(t, ErrorClassDuplicate, invalid.Class)
		})
	}
}

func TestTC003DecodeRejectsExcessiveNesting(t *testing.T) {
	_, err := Decode([]byte(strings.Repeat("[", 20000)))
	var invalid *ValidationError
	require.ErrorAs(t, err, &invalid)
	require.Equal(t, ErrorClassBounds, invalid.Class)
}
