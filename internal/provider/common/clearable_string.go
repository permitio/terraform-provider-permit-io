package common

import (
	"encoding/json"
	"errors"

	"github.com/hashicorp/terraform-plugin-framework/types"
)

// ClearableString is a string field of a request body that the request leaves out,
// sends as null or sends as a string. Declare the field with the omitzero option,
// which leaves out the zero ClearableString. The API reads null as "clear this
// field" and keeps a field the request leaves out; the Go SDK cannot send that
// null.
type ClearableString struct {
	// set is false for a field the request leaves out.
	set bool
	// value is nil for null.
	value *string
}

// ClearableStringOf returns the field to send for s: left out when s is unknown,
// null when s is null, and the string otherwise.
func ClearableStringOf(s types.String) ClearableString {
	if s.IsUnknown() {
		return ClearableString{}
	}
	return ClearableString{set: true, value: s.ValueStringPointer()}
}

// ClearString returns a field that the request sends as null.
func ClearString() ClearableString {
	return ClearableString{set: true}
}

// IsZero reports whether the request leaves the field out, for omitzero.
func (c ClearableString) IsZero() bool {
	return !c.set
}

// MarshalJSON encodes the field as null or as the string. It fails for a field the
// request leaves out, which only a field declared without omitzero encodes: null
// would clear the field in Permit.
func (c ClearableString) MarshalJSON() ([]byte, error) {
	if !c.set {
		return nil, errors.New("common.ClearableString has no value: declare the field " +
			"with the omitzero option")
	}
	return json.Marshal(c.value)
}
