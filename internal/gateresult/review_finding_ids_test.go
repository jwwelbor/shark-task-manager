package gateresult

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTC003ReviewFindingIDsDecodeAndValidate(t *testing.T) {
	tooMany := make([]interface{}, MaxCollectionItems+1)
	for i := range tooMany {
		tooMany[i] = stringsRepeatUnique("F-", i)
	}
	tests := []struct {
		name  string
		ids   interface{}
		class ErrorClass // empty means accepted
		want  []string
	}{
		{name: "absent"},
		{name: "empty list", ids: []interface{}{}},
		{name: "linked", ids: []interface{}{"F-1", "F-2"}, want: []string{"F-1", "F-2"}},
		{name: "maximum length", ids: []interface{}{strings.Repeat("x", IdentityMaxBytes)}, want: []string{strings.Repeat("x", IdentityMaxBytes)}},
		{name: "empty item", ids: []interface{}{""}, class: ErrorClassBounds},
		{name: "oversized item", ids: []interface{}{strings.Repeat("x", IdentityMaxBytes+1)}, class: ErrorClassBounds},
		{name: "duplicate within finding", ids: []interface{}{"F-1", "F-1"}, class: ErrorClassDuplicate},
		{name: "too many", ids: tooMany, class: ErrorClassBounds},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			payload := validPayload()
			if tt.ids != nil {
				payload["findings"].([]interface{})[0].(map[string]interface{})["review_finding_ids"] = tt.ids
			}
			result, err := Decode(encode(t, payload))
			if tt.class == "" {
				require.NoError(t, err)
				assert.ElementsMatch(t, tt.want, result.Findings[0].ReviewFindingIDs)
				return
			}
			var invalid *ValidationError
			require.ErrorAs(t, err, &invalid)
			assert.Equal(t, tt.class, invalid.Class)
			assert.Contains(t, invalid.Field, "findings[0].review_finding_ids")
		})
	}
}
