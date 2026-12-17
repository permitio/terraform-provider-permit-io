package tenant_attributes

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/common"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/providerdata"
)

// Ensure the implementation satisfies the expected interfaces.
var (
	_ datasource.DataSource              = &TenantAttributeDataSource{}
	_ datasource.DataSourceWithConfigure = &TenantAttributeDataSource{}
)

func NewTenantAttributeDataSource() datasource.DataSource {
	return &TenantAttributeDataSource{}
}

type TenantAttributeDataSource struct {
	client tenantAttributesClient
}

func (d *TenantAttributeDataSource) Configure(ctx context.Context,
	request datasource.ConfigureRequest, response *datasource.ConfigureResponse,
) {
	data := providerdata.ConfigureDataSource(ctx, request, response)
	if data == nil {
		return
	}
	d.client = tenantAttributesClient{api: data.API}
}

func (d *TenantAttributeDataSource) Metadata(_ context.Context, request datasource.MetadataRequest, response *datasource.MetadataResponse) {
	response.TypeName = request.ProviderTypeName + "_tenant_attribute"
}

func (d *TenantAttributeDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, response *datasource.SchemaResponse) {
	response.Schema = schema.Schema{
		MarkdownDescription: "Fetches an attribute definition of the built-in `__tenant` resource by key. See [the documentation](https://api.permit.io/v2/redoc#tag/Resource-Attributes/operation/get_resource_attribute) for more information about resource attributes.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "The attribute ID. This is a unique identifier for the attribute.",
			},
			"organization_id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "The organization ID. This is a unique identifier for the organization.",
			},
			"project_id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "The project ID. This is a unique identifier for the project.",
			},
			"environment_id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "The environment ID. This is a unique identifier for the environment.",
			},
			"resource_id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "The ID of the Tenant resource",
			},
			"resource_key": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "The key of the Tenant resource, will always be `__tenant`",
			},
			"created_at": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "The creation timestamp. This is a timestamp for when the object was created.",
			},
			"updated_at": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "The update timestamp. This is a timestamp for when the object was last updated.",
			},
			"key": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "The key of the attribute",
			},
			"type": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "The type of the attribute",
			},
			"description": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "The description of the attribute",
			},
		},
	}
}

func (d *TenantAttributeDataSource) Read(ctx context.Context, request datasource.ReadRequest, response *datasource.ReadResponse) {
	var data tenantAttributeModel

	response.Diagnostics.Append(request.Config.Get(ctx, &data)...)
	if response.Diagnostics.HasError() {
		return
	}

	state, err := d.client.Read(ctx, data.Key.ValueString())
	if err != nil {
		response.Diagnostics.AddError(
			"Unable to read tenant attribute",
			common.APIErrorDetail("read", "tenant attribute", data.Key.ValueString(), err),
		)
		return
	}

	response.Diagnostics.Append(response.State.Set(ctx, &state)...)
}
