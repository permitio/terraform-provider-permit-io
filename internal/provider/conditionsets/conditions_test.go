package conditionsets

import (
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// TestConditionsObject checks which values the conditions validator rejects:
// valid JSON that is not an object. It leaves JSON that is not valid to the
// attribute's type, and passes unknown and null values.
func TestConditionsObject(t *testing.T) {
	tests := []struct {
		name  string
		value types.String
		kind  string
	}{
		{"object", types.StringValue(`{"allOf": []}`), ""},
		{"empty object", types.StringValue(`{}`), ""},
		{"not JSON", types.StringValue(`{"allOf": `), ""},
		{"unknown", types.StringUnknown(), ""},
		{"null value", types.StringNull(), ""},
		{"list", types.StringValue(`[{"subject.team": {"equals": "review"}}]`), "a JSON list"},
		{"string", types.StringValue(`"subject.team"`), "a JSON string"},
		{"number", types.StringValue(`18`), "a JSON number"},
		{"boolean", types.StringValue(`false`), "a JSON boolean"},
		{"JSON null", types.StringValue(`null`), "JSON null"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request := validator.StringRequest{
				Path:        path.Root("conditions"),
				ConfigValue: test.value,
			}
			var response validator.StringResponse
			conditionsObject{}.ValidateString(t.Context(), request, &response)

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
			detail := response.Diagnostics.Errors()[0].Detail()
			if want := "conditions is " + test.kind + ", not a JSON object"; !strings.Contains(
				detail, want) {
				t.Errorf("the error for %s says %q, want it to contain %q", test.value, detail,
					want)
			}
		})
	}
}
