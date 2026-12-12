package providerdata

import (
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/apiclient"
)

// TestConfigure checks the provider data that Configure and ConfigureDataSource
// return: none before the provider is configured, the provider's data after, none
// with an error that names the type for anything else, and none with an error that
// says how to set the environment for provider data without one.
func TestConfigure(t *testing.T) {
	data := &Data{API: apiclient.New(apiclient.Config{Key: "key", ProjectID: "proj",
		EnvironmentID: "env"})}
	withoutEnvironment := &Data{API: apiclient.New(apiclient.Config{Key: "key",
		ProjectID: "proj"})}
	const missingEnvironment = "but the provider has none: its API key is a " +
		"project-level or organization-level key, and neither the environment argument " +
		"nor the PERMITIO_ENVIRONMENT environment variable is set. Set one of them to the " +
		"key or ID of the environment to manage."
	tests := []struct {
		name         string
		providerData any
		want         *Data
		// wantSummary is the summary of the error, after "Unexpected <kind>" when
		// it starts with a space.
		wantSummary string
		wantError   string
	}{
		{name: "before the provider is configured"},
		{name: "provider data", providerData: data, want: data},
		{
			name: "another type", providerData: "client",
			wantSummary: " Configure Type",
			wantError: "Expected *providerdata.Data, got: string. Please report this issue " +
				"to the provider developers.",
		},
		{
			name: "provider data without an environment", providerData: withoutEnvironment,
			wantSummary: "Missing Permit.io environment", wantError: missingEnvironment,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var resourceResp resource.ConfigureResponse
			got := Configure(t.Context(),
				resource.ConfigureRequest{ProviderData: tt.providerData}, &resourceResp)
			checkConfigure(t, "Configure", got, resourceResp.Diagnostics, outcome{
				data: tt.want, summary: summary(tt.wantSummary, "Resource"),
				detail: detail(tt.wantError, "resource"),
			})

			var dataSourceResp datasource.ConfigureResponse
			got = ConfigureDataSource(t.Context(),
				datasource.ConfigureRequest{ProviderData: tt.providerData}, &dataSourceResp)
			checkConfigure(t, "ConfigureDataSource", got, dataSourceResp.Diagnostics, outcome{
				data: tt.want, summary: summary(tt.wantSummary, "Data Source"),
				detail: detail(tt.wantError, "data source"),
			})
		})
	}
}

// TestConfigureWithoutEnvironment checks the provider data that
// ConfigureWithoutEnvironment and ConfigureDataSourceWithoutEnvironment return:
// none before the provider is configured, the provider's data after, with an
// environment or without one, and none with an error that names the type for
// anything else.
func TestConfigureWithoutEnvironment(t *testing.T) {
	data := &Data{API: apiclient.New(apiclient.Config{Key: "key", ProjectID: "proj",
		EnvironmentID: "env"})}
	withoutEnvironment := &Data{API: apiclient.New(apiclient.Config{Key: "key"})}
	tests := []struct {
		name         string
		providerData any
		want         *Data
		wantError    string
	}{
		{name: "before the provider is configured"},
		{name: "provider data", providerData: data, want: data},
		{
			name: "provider data without an environment", providerData: withoutEnvironment,
			want: withoutEnvironment,
		},
		{
			name: "another type", providerData: 1,
			wantError: "Expected *providerdata.Data, got: int. Please report this issue " +
				"to the provider developers.",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var resourceResp resource.ConfigureResponse
			got := ConfigureWithoutEnvironment(t.Context(),
				resource.ConfigureRequest{ProviderData: tt.providerData}, &resourceResp)
			checkConfigure(t, "ConfigureWithoutEnvironment", got, resourceResp.Diagnostics,
				outcome{data: tt.want, summary: "Unexpected Resource Configure Type",
					detail: tt.wantError})

			var dataSourceResp datasource.ConfigureResponse
			got = ConfigureDataSourceWithoutEnvironment(t.Context(),
				datasource.ConfigureRequest{ProviderData: tt.providerData}, &dataSourceResp)
			checkConfigure(t, "ConfigureDataSourceWithoutEnvironment", got,
				dataSourceResp.Diagnostics, outcome{data: tt.want,
					summary: "Unexpected Data Source Configure Type", detail: tt.wantError})
		})
	}
}

// summary returns want, after "Unexpected " and kind when it starts with a space.
func summary(want, kind string) string {
	if strings.HasPrefix(want, " ") {
		return "Unexpected " + kind + want
	}
	return want
}

// detail returns want, after "This <kind> works in a Permit.io environment, " when
// it is about the missing environment.
func detail(want, kind string) string {
	if strings.HasPrefix(want, "but the provider has none") {
		return "This " + kind + " works in a Permit.io environment, " + want
	}
	return want
}

// outcome is what a Configure function should give: its provider data, and the
// summary and detail of its error, or no error when detail is empty.
type outcome struct {
	data            *Data
	summary, detail string
}

// checkConfigure fails the test unless the call named function returned want.data
// and diags hold only an error with want's summary and detail, or nothing when
// want.detail is empty.
func checkConfigure(t *testing.T, function string, got *Data, diags diag.Diagnostics,
	want outcome,
) {
	t.Helper()
	if got != want.data {
		t.Errorf("%s() = %v, want %v", function, got, want.data)
	}
	if want.detail == "" {
		if len(diags) != 0 {
			t.Errorf("%s() diagnostics = %v, want none", function, diags)
		}
		return
	}
	if len(diags) != 1 || !diags.HasError() || diags[0].Summary() != want.summary ||
		!strings.Contains(diags[0].Detail(), want.detail) {
		t.Errorf("%s() diagnostics = %v, want one error %q: %q", function, diags,
			want.summary, want.detail)
	}
}
