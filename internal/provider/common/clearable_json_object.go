package common

import (
	"encoding/json"
	"errors"

	"github.com/hashicorp/terraform-plugin-framework-jsontypes/jsontypes"
)

// ClearableJSONObject is a JSON object field of a request body that the request
// leaves out, sends as null or sends as an object. Declare the field with the
// omitzero option, which leaves out the zero ClearableJSONObject. The API reads
// null as "clear this field" and keeps a field the request leaves out.
type ClearableJSONObject struct {
	// set is false for a field the request leaves out.
	set bool
	// value is nil for null.
	value map[string]any
}

// ClearableJSONObjectOf returns the field to send for an optional and computed
// JSON object attribute whose planned value is planned: left out when planned is
// null or unknown, as it is for a configuration that leaves the attribute out;
// null, which clears the object in Permit, for an empty object; and the planned
// object, with its numbers as written, otherwise. It fails when planned is not a
// JSON object.
func ClearableJSONObjectOf(planned jsontypes.Normalized) (ClearableJSONObject, error) {
	if planned.IsNull() || planned.IsUnknown() {
		return ClearableJSONObject{}, nil
	}
	object, err := DecodeJSONObject(planned.ValueString())
	if err != nil {
		return ClearableJSONObject{}, err
	}
	if len(object) == 0 {
		return ClearableJSONObject{set: true}, nil
	}
	return ClearableJSONObject{set: true, value: object}, nil
}

// IsZero reports whether the request leaves the field out, for omitzero.
func (c ClearableJSONObject) IsZero() bool {
	return !c.set
}

// MarshalJSON encodes the field as null or as the object. It fails for a field the
// request leaves out, which only a field declared without omitzero encodes: null
// would clear the field in Permit.
func (c ClearableJSONObject) MarshalJSON() ([]byte, error) {
	if !c.set {
		return nil, errors.New("common.ClearableJSONObject has no value: declare the " +
			"field with the omitzero option")
	}
	return json.Marshal(c.value)
}
