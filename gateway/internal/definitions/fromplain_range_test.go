package definitions_test

import (
	"encoding/json"
	"testing"

	"github.com/jfillman/autopilot/gateway/internal/definitions"
)

// FromPlain applies the strict decoder's bound (|n| <= 2^53) to a json.Number integer: past it the value is left as sent
// (a json.Number the schema refuses), not turned into an int64.
func TestFromPlainJSONNumberRange(t *testing.T) {
	for _, c := range []struct {
		in   string
		want any
	}{
		{"15", int64(15)},
		{"9007199254740992", int64(1 << 53)},
		{"-9007199254740992", int64(-(1 << 53))},
		{"9007199254740993", json.Number("9007199254740993")},
		{"-9007199254740993", json.Number("-9007199254740993")},
	} {
		if got := definitions.FromPlain(json.Number(c.in)); got != c.want {
			t.Errorf("FromPlain(json.Number(%s)) = %#v (%T), want %#v", c.in, got, got, c.want)
		}
		// the strict path agrees on which of these it takes
		_, err := definitions.DecodeJSON([]byte(c.in))
		if _, refused := c.want.(json.Number); refused != (err != nil) {
			t.Errorf("DecodeJSON(%s) err=%v, disagrees with FromPlain", c.in, err)
		}
	}
}
