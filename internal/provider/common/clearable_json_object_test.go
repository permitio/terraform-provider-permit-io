package common

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework-jsontypes/jsontypes"
)

// TestClearableJSONObjectOf checks the field sent for each planned value of an
// optional and computed JSON object attribute: nothing for null or unknown, which
// keeps the object in Permit; null, which clears it, for an empty object; and the
// planned object as written, numbers beyond 2^53 included, otherwise.
func TestClearableJSONObjectOf(t *testing.T) {
	type body struct {
		Attributes ClearableJSONObject `json:"attributes,omitzero"`
	}
	for _, tt := range []struct {
		name    string
		planned jsontypes.Normalized
		want    string
	}{
		{"null", jsontypes.NewNormalizedNull(), `{}`},
		{"unknown", jsontypes.NewNormalizedUnknown(), `{}`},
		{"empty", jsontypes.NewNormalizedValue(` { } `), `{"attributes":null}`},
		{"set", jsontypes.NewNormalizedValue(`{"tier": "gold"}`),
			`{"attributes":{"tier":"gold"}}`},
		{"exact number", jsontypes.NewNormalizedValue(`{"n": 9007199254740993}`),
			`{"attributes":{"n":9007199254740993}}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			field, err := ClearableJSONObjectOf(tt.planned)
			if err != nil {
				t.Fatalf("ClearableJSONObjectOf: %v", err)
			}
			got, err := json.Marshal(body{Attributes: field})
			if err != nil {
				t.Fatalf("json.Marshal: %v", err)
			}
			if string(got) != tt.want {
				t.Errorf("json.Marshal = %s, want %s", got, tt.want)
			}
		})
	}
}

// TestClearableJSONObjectOfNotAnObject checks that a planned value that is not a
// JSON object fails with the decoding error instead of being sent.
func TestClearableJSONObjectOfNotAnObject(t *testing.T) {
	_, err := ClearableJSONObjectOf(jsontypes.NewNormalizedValue(`[1]`))
	if err == nil {
		t.Fatal("ClearableJSONObjectOf of a JSON array returned no error")
	}
	_, err = ClearableJSONObjectOf(jsontypes.NewNormalizedValue(`null`))
	if !errors.Is(err, errNotJSONObject) {
		t.Errorf("ClearableJSONObjectOf of JSON null = %v, want errNotJSONObject", err)
	}
}

// TestOptionalJSONObject checks the object a create sends for an optional JSON
// object attribute: nil, which omitempty leaves out, for null, and the object as
// written otherwise.
func TestOptionalJSONObject(t *testing.T) {
	got, err := OptionalJSONObject(jsontypes.NewNormalizedNull())
	if err != nil || got != nil {
		t.Errorf("OptionalJSONObject(null) = %v, %v; want nil, nil", got, err)
	}
	got, err = OptionalJSONObject(jsontypes.NewNormalizedValue(`{"n": 9007199254740993}`))
	if err != nil {
		t.Fatalf("OptionalJSONObject: %v", err)
	}
	encoded, err := json.Marshal(got)
	if err != nil || string(encoded) != `{"n":9007199254740993}` {
		t.Errorf("OptionalJSONObject encodes as %s, %v; want {\"n\":9007199254740993}",
			encoded, err)
	}
	if _, err := OptionalJSONObject(jsontypes.NewNormalizedValue(`"gold"`)); err == nil {
		t.Error("OptionalJSONObject of a JSON string returned no error")
	}
}

// TestClearableJSONObjectWithoutOmitzeroFailsToEncode checks that a zero
// ClearableJSONObject in a field declared without omitzero fails to encode, instead
// of sending null, which the API reads as "clear this field", for a field that the
// request means to leave out. A cleared field still encodes as null.
func TestClearableJSONObjectWithoutOmitzeroFailsToEncode(t *testing.T) {
	got, err := json.Marshal(struct {
		Attributes ClearableJSONObject `json:"attributes"`
	}{})
	if err == nil {
		t.Fatalf("json.Marshal = %s, want an error", got)
	}
	if !strings.Contains(err.Error(), "omitzero") {
		t.Errorf("json.Marshal error = %q, want it to name omitzero", err)
	}

	cleared, err := ClearableJSONObjectOf(jsontypes.NewNormalizedValue(`{}`))
	if err != nil {
		t.Fatalf("ClearableJSONObjectOf: %v", err)
	}
	got, err = json.Marshal(struct {
		Attributes ClearableJSONObject `json:"attributes"`
	}{Attributes: cleared})
	if err != nil {
		t.Fatalf("json.Marshal of a cleared field: %v", err)
	}
	if want := `{"attributes":null}`; string(got) != want {
		t.Errorf("json.Marshal = %s, want %s", got, want)
	}
}
