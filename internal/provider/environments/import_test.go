package environments

import (
	"context"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// TestImportState imports an environment by its key alone, which takes the
// provider's project, and by its project and key, and checks that an ID without a
// project fails when the provider has none either.
func TestImportState(t *testing.T) {
	tests := []struct {
		name, providerProject, id string
		// wantProject and wantKey are the imported attributes, or wantSummary and
		// wantError the error's summary, "Missing Permit.io project" when it is empty,
		// and detail.
		wantProject, wantKey, wantSummary, wantError string
	}{
		{
			name: "key in the provider's project", providerProject: "proj-id", id: "staging",
			wantProject: "proj-id", wantKey: "staging",
		},
		{
			name: "project and key", providerProject: "proj-id", id: "billing:staging",
			wantProject: "billing", wantKey: "staging",
		},
		{
			name: "project and key without a provider project", id: "billing:staging",
			wantProject: "billing", wantKey: "staging",
		},
		{
			name: "empty project", providerProject: "proj-id", id: ":staging",
			wantSummary: "Invalid import ID", wantError: `Expected an import ID in the ` +
				`format "project:environment" or "environment", got ":staging".`,
		},
		{
			name: "key without a provider project", id: "staging",
			wantError: `The import ID "staging" names no project, and the provider has ` +
				`none: its API key is an organization-level key, and neither its project ` +
				`argument nor the PERMITIO_PROJECT environment variable is set. Import the ` +
				`environment as "project:staging".`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := &EnvironmentResource{providerProject: tt.providerProject}

			state, diags := importState(t, r, tt.id)

			if tt.wantError != "" {
				wantSummary := tt.wantSummary
				if wantSummary == "" {
					wantSummary = "Missing Permit.io project"
				}
				if len(diags) != 1 || diags[0].Summary() != wantSummary ||
					!strings.Contains(diags[0].Detail(), tt.wantError) {
					t.Errorf("ImportState(%q) diagnostics = %v, want the error %q", tt.id,
						diags, tt.wantError)
				}
				return
			}
			if diags.HasError() {
				t.Fatalf("ImportState(%q) failed: %v", tt.id, diags)
			}
			for attribute, want := range map[string]string{
				"project": tt.wantProject, "key": tt.wantKey,
			} {
				var got types.String
				state.GetAttribute(t.Context(), path.Root(attribute), &got)
				if got.ValueString() != want {
					t.Errorf("ImportState(%q) %s = %q, want %q", tt.id, attribute, got, want)
				}
			}
		})
	}
}

// importState calls r's ImportState with id on an empty state.
func importState(t *testing.T, r *EnvironmentResource, id string) (
	tfsdk.State, diag.Diagnostics,
) {
	t.Helper()
	ctx := context.Background()
	var schema resource.SchemaResponse
	r.Schema(ctx, resource.SchemaRequest{}, &schema)
	response := resource.ImportStateResponse{State: tfsdk.State{
		Schema: schema.Schema,
		Raw:    tftypes.NewValue(schema.Schema.Type().TerraformType(ctx), nil),
	}}
	r.ImportState(ctx, resource.ImportStateRequest{ID: id}, &response)
	return response.State, response.Diagnostics
}
