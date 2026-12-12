// Package providerdata holds what the provider's Configure gives each resource and
// data source.
package providerdata

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/permitio/permit-golang/pkg/permit"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/apiclient"
)

// Data is what the provider's Configure gives each resource and data source: the
// SDK client, and the client that the requests the provider sends itself go
// through. Both use the same HTTP client, URL and API key, in the same project and
// environment.
type Data struct {
	Client *permit.Client
	API    *apiclient.Client
}

// Configure returns the provider data of a resource's Configure, or nil before the
// provider is configured, when Terraform validates a configuration.
func Configure(
	_ context.Context, request resource.ConfigureRequest, response *resource.ConfigureResponse,
) *Data {
	return providerData(request.ProviderData, "Resource", &response.Diagnostics)
}

// ConfigureDataSource returns the provider data of a data source's Configure, or nil
// before the provider is configured, when Terraform validates a configuration.
func ConfigureDataSource(
	_ context.Context, request datasource.ConfigureRequest, response *datasource.ConfigureResponse,
) *Data {
	return providerData(request.ProviderData, "Data Source", &response.Diagnostics)
}

// providerData returns data as the provider data, or nil when data is nil. It adds
// an error to diags for any other type, which only a bug in the provider can give.
func providerData(data any, kind string, diags *diag.Diagnostics) *Data {
	if data == nil {
		return nil
	}
	providerData, ok := data.(*Data)
	if !ok {
		diags.AddError("Unexpected "+kind+" Configure Type",
			fmt.Sprintf("Expected *providerdata.Data, got: %T. Please report this issue "+
				"to the provider developers.", data))
		return nil
	}
	return providerData
}
