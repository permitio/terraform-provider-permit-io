package common

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-jsontypes/jsontypes"
)

// errNotJSONObject is the error for a JSON attribute that holds valid JSON other
// than an object, such as null or a list.
var errNotJSONObject = errors.New("want a JSON object, such as jsonencode({ ... }) returns")

// DecodeJSONObject decodes value, the JSON object a JSON attribute holds, for a
// request to the Permit API. It keeps each number as the json.Number the
// configuration wrote, which the SDK encodes as written, so an integer beyond 2^53
// reaches the API exact instead of rounded to a float64.
func DecodeJSONObject(value string) (map[string]any, error) {
	decoder := json.NewDecoder(strings.NewReader(value))
	decoder.UseNumber()
	var object map[string]any
	if err := decoder.Decode(&object); err != nil {
		return nil, fmt.Errorf("decoding the JSON %s: %w", value, err)
	}
	if object == nil {
		return nil, fmt.Errorf("decoding the JSON %s: %w", value, errNotJSONObject)
	}
	return object, nil
}

// JSONObjectValue returns object, a JSON object decoded from a Permit API answer,
// as the value of a JSON attribute whose plan or prior state holds prior. The
// numbers of object are json.Number, which the SDK keeps as the API wrote them, or
// float64, which a provider's own request decodes and which rounds an integer
// beyond 2^53. So when prior holds the same object, with its numbers compared as
// float64, JSONObjectValue returns prior, with the exact numbers, key order and
// whitespace the configuration wrote.
func JSONObjectValue(object map[string]any, prior jsontypes.Normalized) (
	jsontypes.Normalized, error,
) {
	if holdsObject(prior, object) {
		return prior, nil
	}
	encoded, err := json.Marshal(object)
	if err != nil {
		return jsontypes.Normalized{}, fmt.Errorf("encoding the JSON object: %w", err)
	}
	return jsontypes.NewNormalizedValue(string(encoded)), nil
}

// OptionalJSONObjectValue is JSONObjectValue for an optional attribute. It is null
// when the API holds no object or an empty one, unless prior is an empty object,
// so that an attribute left out of the configuration stays null.
func OptionalJSONObjectValue(object map[string]any, prior jsontypes.Normalized) (
	jsontypes.Normalized, error,
) {
	if len(object) == 0 && !holdsObject(prior, object) {
		return jsontypes.NewNormalizedNull(), nil
	}
	return JSONObjectValue(object, prior)
}

// OptionalJSONObject returns the object an optional JSON object attribute holds,
// for a request that creates an object, with its numbers as written. It is nil
// when value is null or unknown, so that a field with omitempty is left out. It
// fails when value is not a JSON object.
func OptionalJSONObject(value jsontypes.Normalized) (map[string]any, error) {
	if value.IsNull() || value.IsUnknown() {
		return nil, nil
	}
	return DecodeJSONObject(value.ValueString())
}

// holdsObject reports whether prior is a JSON object that holds object, with the
// numbers of both compared as float64. An API answer without the object and one
// with an empty object are the same.
func holdsObject(prior jsontypes.Normalized, object map[string]any) bool {
	if prior.IsNull() || prior.IsUnknown() {
		return false
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(prior.ValueString()), &decoded); err != nil ||
		decoded == nil {
		return false
	}
	if len(decoded) == 0 && len(object) == 0 {
		return true
	}
	return reflect.DeepEqual(decoded, numbersAsFloat64(object))
}

// numbersAsFloat64 returns value with each json.Number in it, at any depth, as the
// float64 that json.Unmarshal decodes the same number to. A number that is not a
// float64 stays a json.Number, which equals nothing that was decoded as a float64.
func numbersAsFloat64(value any) any {
	switch typed := value.(type) {
	case json.Number:
		if number, err := typed.Float64(); err == nil {
			return number
		}
	case map[string]any:
		converted := make(map[string]any, len(typed))
		for key, item := range typed {
			converted[key] = numbersAsFloat64(item)
		}
		return converted
	case []any:
		converted := make([]any, len(typed))
		for i, item := range typed {
			converted[i] = numbersAsFloat64(item)
		}
		return converted
	}
	return value
}
