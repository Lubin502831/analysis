package hooks

import (
	"bytes"
	"encoding/json"
	"strconv"
)

// HasMCPToolOutput mirrors the reference consumer's JavaScript truthiness.
// In particular [] is an explicit empty replacement; "", false, null and
// every representation of numeric zero leave the previous output untouched.
// Shape validation belongs to the tool-result conversion layer.
func (r Result) HasMCPToolOutput() bool {
	raw := bytes.TrimSpace(r.UpdatedMCPToolOutput)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) || bytes.Equal(raw, []byte("false")) {
		return false
	}
	if raw[0] == '"' {
		var s string
		return json.Unmarshal(raw, &s) == nil && s != ""
	}
	if raw[0] == '-' || (raw[0] >= '0' && raw[0] <= '9') {
		number, _ := strconv.ParseFloat(string(raw), 64)
		return number != 0
	}
	return true
}
