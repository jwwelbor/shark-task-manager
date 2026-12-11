package gateresult

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestTC003DecodeRejectsEquivalentMemberSpellings(t *testing.T) {
	for _, alias := range []string{"Findings", "FINDINGS", `findings`, "findingſ"} {
		t.Run(alias, func(t *testing.T) {
			data := `{"schema_version":1,"summary":"s","findings":[],"` + alias + `":[]}`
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
