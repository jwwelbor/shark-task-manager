package jsonguard

import (
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestTC003CheckMembersRejectsEquivalentMemberNames(t *testing.T) {
	for name, body := range map[string]string{
		"exact":            `{"findings":[],"findings":[]}`,
		"case":             `{"findings":[],"Findings":[]}`,
		"escaped":          `{"findings":[],"\u0066indings":[]}`,
		"kelvin sign":      `{"kind":1,"` + "K" + `ind":2}`,
		"long s":           `{"s":1,"` + "ſ" + `":2}`,
		"nested in arrays": `{"a":[[{"b":1,"B":2}]]}`,
	} {
		t.Run(name, func(t *testing.T) {
			var duplicate *DuplicateMemberError
			require.ErrorAs(t, CheckMembers([]byte(body)), &duplicate)
		})
	}
}

func TestTC003CheckMembersAcceptsDistinctMembers(t *testing.T) {
	for _, body := range []string{`{"a":1,"b":{"a":2},"c":[{"a":3},{"a":4}]}`, `[]`, `"a"`, `null`} {
		require.NoError(t, CheckMembers([]byte(body)), body)
	}
}

func TestTC003CheckMembersBoundsNesting(t *testing.T) {
	nest := func(depth int) []byte {
		return []byte(strings.Repeat("[", depth) + strings.Repeat("]", depth))
	}
	require.NoError(t, CheckMembers(nest(MaxDepth)))
	require.ErrorIs(t, CheckMembers(nest(MaxDepth+1)), ErrTooDeep)
	require.ErrorIs(t, CheckMembers([]byte(strings.Repeat(`{"a":`, MaxDepth+1))), ErrTooDeep)
}

func TestTC003UnmarshalReportsMalformedAndAmbiguousInput(t *testing.T) {
	var target struct {
		A int `json:"a"`
	}
	require.NoError(t, Unmarshal([]byte(`{"a":1,"unknown":2}`), &target))
	require.Equal(t, 1, target.A)
	err := Unmarshal([]byte(`{`), &target)
	require.Error(t, err)
	var duplicate *DuplicateMemberError
	require.False(t, errors.As(err, &duplicate))
	require.ErrorAs(t, Unmarshal([]byte(`{"a":1,"A":2}`), &target), &duplicate)
}
