package resource_instances

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// TestAttributesObjectValidatorAccepts checks that the attributes validator
// reports nothing for an object, for a null or unknown value, and for JSON that is
// not valid, which the attribute's JSON type reports itself.
func TestAttributesObjectValidatorAccepts(t *testing.T) {
	values := map[string]types.String{
		"object":       types.StringValue(`{"pages": 12}`),
		"empty object": types.StringValue(`{}`),
		"null":         types.StringNull(),
		"unknown":      types.StringUnknown(),
		"not JSON":     types.StringValue(`{"pages": `),
	}
	for name, value := range values {
		t.Run(name, func(t *testing.T) {
			request := validator.StringRequest{Path: path.Root("attributes"), ConfigValue: value}
			var response validator.StringResponse

			attributesObjectValidator{}.ValidateString(t.Context(), request, &response)

			if response.Diagnostics.HasError() {
				t.Errorf("ValidateString(%s) = %v, want no error", value, response.Diagnostics)
			}
		})
	}
}
