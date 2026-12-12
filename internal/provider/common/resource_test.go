package common

import (
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/config"
)

// TestConfigure checks the provider data that Configure and ConfigureDataSource
// return: none before the provider is configured, the provider's data after, and
// none with an error that names the type for anything else.
func TestConfigure(t *testing.T) {
	data := &ProviderData{API: config.API{Key: "key"}}
	tests := []struct {
		name         string
		providerData any
		want         *ProviderData
		wantError    string
	}{
		{name: "before the provider is configured"},
		{name: "provider data", providerData: data, want: data},
		{
			name: "another type", providerData: "client",
			wantError: "Expected *common.ProviderData, got: string. Please report this issue " +
				"to the provider developers.",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var resourceResp resource.ConfigureResponse
			got := Configure(t.Context(),
				resource.ConfigureRequest{ProviderData: tt.providerData}, &resourceResp)
			checkConfigure(t, "Configure", got, resourceResp.Diagnostics, tt.want,
				"Unexpected Resource Configure Type", tt.wantError)

			var dataSourceResp datasource.ConfigureResponse
			got = ConfigureDataSource(t.Context(),
				datasource.ConfigureRequest{ProviderData: tt.providerData}, &dataSourceResp)
			checkConfigure(t, "ConfigureDataSource", got, dataSourceResp.Diagnostics, tt.want,
				"Unexpected Data Source Configure Type", tt.wantError)
		})
	}
}

// checkConfigure fails the test unless the call named function returned want and
// diags hold only an error with this summary and detail, or nothing when detail is
// empty.
func checkConfigure(t *testing.T, function string, got *ProviderData, diags diag.Diagnostics,
	want *ProviderData, summary, detail string,
) {
	t.Helper()
	if got != want {
		t.Errorf("%s() = %v, want %v", function, got, want)
	}
	if detail == "" {
		if len(diags) != 0 {
			t.Errorf("%s() diagnostics = %v, want none", function, diags)
		}
		return
	}
	if len(diags) != 1 || !diags.HasError() || diags[0].Summary() != summary ||
		!strings.Contains(diags[0].Detail(), detail) {
		t.Errorf("%s() diagnostics = %v, want one error %q: %q", function, diags, summary,
			detail)
	}
}
