package common

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
)

// TestClearableStringJSON checks that a ClearableString field with omitzero is left
// out for an unknown value, sent as null for a null value or ClearString, and sent
// as the string otherwise, "" included.
func TestClearableStringJSON(t *testing.T) {
	type body struct {
		Description ClearableString `json:"description,omitzero"`
	}
	for _, tt := range []struct {
		name  string
		field ClearableString
		want  string
	}{
		{"zero", ClearableString{}, `{}`},
		{"unknown", ClearableStringOf(types.StringUnknown()), `{}`},
		{"null", ClearableStringOf(types.StringNull()), `{"description":null}`},
		{"cleared", ClearString(), `{"description":null}`},
		{"empty", ClearableStringOf(types.StringValue("")), `{"description":""}`},
		{"set", ClearableStringOf(types.StringValue("d")), `{"description":"d"}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := json.Marshal(body{Description: tt.field})
			if err != nil {
				t.Fatalf("json.Marshal: %v", err)
			}
			if string(got) != tt.want {
				t.Errorf("json.Marshal = %s, want %s", got, tt.want)
			}
		})
	}
}

// TestClearableStringWithoutOmitzeroFailsToEncode checks that a zero ClearableString
// in a field declared without omitzero, or with omitempty, fails to encode, instead
// of sending null, which the API reads as "clear this field", for a field that the
// request means to leave out. A cleared field still encodes as null.
func TestClearableStringWithoutOmitzeroFailsToEncode(t *testing.T) {
	for _, tt := range []struct {
		name string
		body any
	}{
		{"no options", struct {
			Description ClearableString `json:"description"`
		}{}},
		{"omitempty", struct {
			Description ClearableString `json:"description,omitempty"`
		}{}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := json.Marshal(tt.body)
			if err == nil {
				t.Fatalf("json.Marshal = %s, want an error", got)
			}
			if !strings.Contains(err.Error(), "omitzero") {
				t.Errorf("json.Marshal error = %q, want it to name omitzero", err)
			}
		})
	}

	got, err := json.Marshal(struct {
		Description ClearableString `json:"description"`
	}{Description: ClearString()})
	if err != nil {
		t.Fatalf("json.Marshal of a cleared field: %v", err)
	}
	if want := `{"description":null}`; string(got) != want {
		t.Errorf("json.Marshal = %s, want %s", got, want)
	}
}
