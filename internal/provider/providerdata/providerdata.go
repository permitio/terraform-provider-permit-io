// Package providerdata holds what the provider's Configure gives each resource and
// data source.
package providerdata

import (
	"context"
	"fmt"
	"strings"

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

// Configure returns the provider data of a resource that manages objects of an
// environment, or nil before the provider is configured, when Terraform validates a
// configuration. It adds an error and returns nil when the provider has no
// environment.
func Configure(
	_ context.Context, request resource.ConfigureRequest, response *resource.ConfigureResponse,
) *Data {
	return environmentData(request.ProviderData, "Resource", &response.Diagnostics)
}

// ConfigureDataSource returns the provider data of a data source that reads objects
// of an environment, or nil before the provider is configured, when Terraform
// validates a configuration. It adds an error and returns nil when the provider has
// no environment.
func ConfigureDataSource(
	_ context.Context, request datasource.ConfigureRequest, response *datasource.ConfigureResponse,
) *Data {
	return environmentData(request.ProviderData, "Data Source", &response.Diagnostics)
}

// ConfigureWithoutEnvironment returns the provider data of a resource that
// manages objects outside an environment, such as an environment itself, or nil
// before the provider is configured, when Terraform validates a configuration.
// Unlike Configure, it takes provider data without an environment.
func ConfigureWithoutEnvironment(
	_ context.Context, request resource.ConfigureRequest, response *resource.ConfigureResponse,
) *Data {
	return providerData(request.ProviderData, "Resource", &response.Diagnostics)
}

// ConfigureDataSourceWithoutEnvironment returns the provider data of a data source
// that reads objects outside the provider's environment, such as the API key of an
// environment it names, or nil before the provider is configured, when Terraform
// validates a configuration. Unlike ConfigureDataSource, it takes provider data
// without an environment.
func ConfigureDataSourceWithoutEnvironment(
	_ context.Context, request datasource.ConfigureRequest, response *datasource.ConfigureResponse,
) *Data {
	return providerData(request.ProviderData, "Data Source", &response.Diagnostics)
}

// environmentData returns data as the provider data, as providerData does. It adds
// an error to diags and returns nil for provider data without an environment,
// which a project-level or organization-level API key gives when no environment is
// set. Without one, every request would have an empty environment in its path,
// which the API answers 404, so every object would look deleted.
func environmentData(data any, kind string, diags *diag.Diagnostics) *Data {
	typed := providerData(data, kind, diags)
	if typed == nil {
		return nil
	}
	if typed.API.EnvironmentID() == "" {
		diags.AddError("Missing Permit.io environment",
			"This "+strings.ToLower(kind)+" works in a Permit.io environment, but the "+
				"provider has none: its API key is a project-level or organization-level "+
				"key, and neither the environment argument nor the PERMITIO_ENVIRONMENT "+
				"environment variable is set. Set one of them to the key or ID of the "+
				"environment to manage.")
		return nil
	}
	return typed
}

// providerData returns data as the provider data of a resource or data source of
// kind, such as "Resource", or nil when data is nil. It adds an error to diags for
// any other type, which only a bug in the provider can give.
func providerData(data any, kind string, diags *diag.Diagnostics) *Data {
	if data == nil {
		return nil
	}
	typed, ok := data.(*Data)
	if !ok {
		diags.AddError("Unexpected "+kind+" Configure Type",
			fmt.Sprintf("Expected *providerdata.Data, got: %T. Please report this issue "+
				"to the provider developers.", data))
		return nil
	}
	return typed
}
