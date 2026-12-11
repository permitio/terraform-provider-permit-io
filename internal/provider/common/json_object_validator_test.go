package common

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// TestJSONObject checks which values the JSONObject validator rejects: valid JSON
// that is not an object. Each error is at the attribute, with the summary given
// and the detail format filled with what the value is. JSON that is not valid is
// left to the attribute's JSON type, and unknown and null values pass.
func TestJSONObject(t *testing.T) {
	const summary = "Invalid settings"
	const detailFormat = "settings must be a JSON object, not %s."
	tests := []struct {
		name  string
		value types.String
		kind  string
	}{
		{"object", types.StringValue(`{"tier": "gold"}`), ""},
		{"empty object", types.StringValue(`{}`), ""},
		{"not JSON", types.StringValue(`{"tier": `), ""},
		{"empty string", types.StringValue(``), ""},
		{"unknown", types.StringUnknown(), ""},
		{"null value", types.StringNull(), ""},
		{"array", types.StringValue(`[{"tier": "gold"}]`), "an array"},
		{"string", types.StringValue(`"gold"`), "a string"},
		{"number", types.StringValue(`12`), "a number"},
		{"boolean", types.StringValue(`false`), "a boolean"},
		{"JSON null", types.StringValue(`null`), "null"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request := validator.StringRequest{
				Path:        path.Root("settings"),
				ConfigValue: test.value,
			}
			var response validator.StringResponse

			JSONObject(summary, detailFormat).ValidateString(t.Context(), request, &response)

			if test.kind == "" {
				if response.Diagnostics.HasError() {
					t.Errorf("%s was rejected: %v", test.value, response.Diagnostics)
				}
				return
			}
			if response.Diagnostics.ErrorsCount() != 1 {
				t.Fatalf("%s gave %d errors, want 1: %v", test.value,
					response.Diagnostics.ErrorsCount(), response.Diagnostics)
			}
			got := response.Diagnostics.Errors()[0]
			wantDetail := "settings must be a JSON object, not " + test.kind + "."
			if got.Summary() != summary || got.Detail() != wantDetail {
				t.Errorf("the error for %s is %q: %q, want %q: %q", test.value, got.Summary(),
					got.Detail(), summary, wantDetail)
			}
			withPath, ok := got.(interface{ Path() path.Path })
			if !ok || !withPath.Path().Equal(path.Root("settings")) {
				t.Errorf("the error for %s is not at the attribute settings: %v", test.value,
					got)
			}
		})
	}
}

// TestJSONObjectDescription checks the description the schema golden file and the
// docs show for the validator, whatever its error text.
func TestJSONObjectDescription(t *testing.T) {
	v := JSONObject("Invalid settings", "settings is %s")
	for name, got := range map[string]string{
		"Description":         v.Description(t.Context()),
		"MarkdownDescription": v.MarkdownDescription(t.Context()),
	} {
		if want := "value must be a JSON object"; got != want {
			t.Errorf("%s() = %q, want %q", name, got, want)
		}
	}
}
