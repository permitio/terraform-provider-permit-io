package relationship_tuples

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// TestInstanceReference checks which values the validator of subject and object
// accepts, and the error summary of each value it rejects.
func TestInstanceReference(t *testing.T) {
	tests := []struct {
		name        string
		value       types.String
		wantSummary string // "" means accepted
	}{
		{name: "resource and instance keys", value: types.StringValue("folder:q3-reports_2")},
		{
			name:  "instance key that is a UUID",
			value: types.StringValue("folder:4f6c1e2a-7b3d-4c5e-9f8a-1b2c3d4e5f60"),
		},
		{name: "null", value: types.StringNull()},
		{name: "unknown", value: types.StringUnknown()},
		{
			name: "resource key only", value: types.StringValue("folder"),
			wantSummary: "Invalid resource instance",
		},
		{
			name: "empty instance key", value: types.StringValue("folder:"),
			wantSummary: "Invalid resource instance",
		},
		{
			name: "empty resource key", value: types.StringValue(":reports"),
			wantSummary: "Invalid resource instance",
		},
		{
			name: "three parts", value: types.StringValue("folder:reports:2024"),
			wantSummary: "Invalid resource instance",
		},
		{
			name: "character a key cannot hold", value: types.StringValue("folder:q3 reports"),
			wantSummary: "Invalid resource instance",
		},
		{
			name:        "resource ID",
			value:       types.StringValue("4f6c1e2a7b3d4c5e9f8a1b2c3d4e5f60:reports"),
			wantSummary: "Expected a key, got an ID",
		},
		{
			name:        "dashed resource ID",
			value:       types.StringValue("4f6c1e2a-7b3d-4c5e-9f8a-1b2c3d4e5f60:reports"),
			wantSummary: "Expected a key, got an ID",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var response validator.StringResponse

			instanceReference{}.ValidateString(t.Context(), validator.StringRequest{
				Path: path.Root("subject"), ConfigValue: tt.value,
			}, &response)

			errs := response.Diagnostics.Errors()
			if tt.wantSummary == "" {
				if len(response.Diagnostics) != 0 {
					t.Errorf("diagnostics = %v, want none", response.Diagnostics)
				}
				return
			}
			if len(errs) != 1 || len(response.Diagnostics) != 1 ||
				errs[0].Summary() != tt.wantSummary {
				t.Errorf("diagnostics = %v, want one error %q", response.Diagnostics,
					tt.wantSummary)
			}
		})
	}
}
