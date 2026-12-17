package tenant_attributes

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/common"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/providerdata"
)

// Ensure the implementation satisfies the expected interfaces.
var (
	_ resource.Resource                = &TenantAttributeResource{}
	_ resource.ResourceWithConfigure   = &TenantAttributeResource{}
	_ resource.ResourceWithImportState = &TenantAttributeResource{}
)

func NewTenantAttributeResource() resource.Resource {
	return &TenantAttributeResource{}
}

type TenantAttributeResource struct {
	client tenantAttributesClient
}

func (c *TenantAttributeResource) Metadata(_ context.Context, request resource.MetadataRequest, response *resource.MetadataResponse) {
	response.TypeName = request.ProviderTypeName + "_tenant_attribute"
}

func (c *TenantAttributeResource) Configure(ctx context.Context, request resource.ConfigureRequest, response *resource.ConfigureResponse) {
	data := providerdata.Configure(ctx, request, response)
	if data == nil {
		return
	}
	c.client = tenantAttributesClient{api: data.API}
}

// Schema defines the schema for the tenant attribute resource.
func (c *TenantAttributeResource) Schema(_ context.Context, _ resource.SchemaRequest, response *resource.SchemaResponse) {
	attributes := common.CreateBaseResourceSchema()

	// Tenant attributes does not have a name attribute
	delete(attributes, "name")

	attributes["resource_id"] = schema.StringAttribute{
		Computed:            true,
		MarkdownDescription: "The ID of the Tenant resource",
	}
	attributes["resource_key"] = schema.StringAttribute{
		Computed:            true,
		MarkdownDescription: "The key of the Tenant resource, will always be `__tenant`",
	}
	attributes["key"] = schema.StringAttribute{
		Required:            true,
		MarkdownDescription: "The key of the attribute. Changing it replaces the attribute.",
		PlanModifiers: []planmodifier.String{
			stringplanmodifier.RequiresReplace(),
		},
	}
	attributes["type"] = schema.StringAttribute{
		Required:            true,
		MarkdownDescription: common.AttributeTypeDescription,
		Validators: []validator.String{
			common.AttributeTypeValidator{Subject: "tenant attribute"},
		},
	}
	attributes["description"] = schema.StringAttribute{
		Optional: true,
		Computed: true,
		MarkdownDescription: "The description of the attribute. Leaving it out keeps the " +
			"current description; set it to `\"\"` to clear it.",
		PlanModifiers: []planmodifier.String{
			stringplanmodifier.UseNonNullStateForUnknown(),
		},
	}

	response.Schema = schema.Schema{
		Attributes:          attributes,
		MarkdownDescription: "Manages an attribute definition on the built-in `__tenant` resource. Tenant attributes can be used in ABAC condition sets. See [the documentation](https://api.permit.io/v2/redoc#tag/Resource-Attributes/operation/create_resource_attribute) for more information about resource attributes.",
	}
}

func (c *TenantAttributeResource) Create(ctx context.Context, request resource.CreateRequest, response *resource.CreateResponse) {
	var model tenantAttributeModel

	response.Diagnostics.Append(request.Plan.Get(ctx, &model)...)

	if response.Diagnostics.HasError() {
		return
	}

	reality, err := c.client.Create(ctx, model)

	if err != nil {
		response.Diagnostics.AddError(
			"Failed creating tenant attribute",
			common.APIErrorDetail("create", "tenant attribute", model.Key.ValueString(), err),
		)
		return
	}

	response.Diagnostics.Append(response.State.Set(ctx, reality)...)
}

func (c *TenantAttributeResource) Read(ctx context.Context, request resource.ReadRequest, response *resource.ReadResponse) {
	var model tenantAttributeModel

	response.Diagnostics.Append(request.State.Get(ctx, &model)...)

	if response.Diagnostics.HasError() {
		return
	}

	reality, err := c.client.Read(ctx, model.Key.ValueString())

	if err != nil {
		if common.IsNotFoundErr(err) {
			response.State.RemoveResource(ctx)
			return
		}
		response.Diagnostics.AddError(
			"Failed reading tenant attribute",
			common.APIErrorDetail("read", "tenant attribute", model.Key.ValueString(), err),
		)
		return
	}

	response.Diagnostics.Append(response.State.Set(ctx, reality)...)
}

func (c *TenantAttributeResource) Update(ctx context.Context, request resource.UpdateRequest, response *resource.UpdateResponse) {
	var model tenantAttributeModel

	response.Diagnostics.Append(request.Plan.Get(ctx, &model)...)

	if response.Diagnostics.HasError() {
		return
	}

	reality, err := c.client.Update(ctx, model.Key.ValueString(), model)
	if err != nil {
		response.Diagnostics.AddError(
			"Failed updating tenant attribute",
			common.APIErrorDetail("update", "tenant attribute", model.Key.ValueString(), err),
		)
		return
	}

	response.Diagnostics.Append(response.State.Set(ctx, reality)...)
}

func (c *TenantAttributeResource) Delete(ctx context.Context, request resource.DeleteRequest, response *resource.DeleteResponse) {
	var model tenantAttributeModel

	response.Diagnostics.Append(request.State.Get(ctx, &model)...)

	if response.Diagnostics.HasError() {
		return
	}

	err := c.client.Delete(ctx, model.Key.ValueString())

	if err != nil && !common.IsNotFoundErr(err) {
		response.Diagnostics.AddError(
			"Failed deleting tenant attribute",
			common.APIErrorDetail("delete", "tenant attribute", model.Key.ValueString(), err),
		)
		return
	}
}

// ImportState imports a tenant attribute by its key.
func (c *TenantAttributeResource) ImportState(
	ctx context.Context, request resource.ImportStateRequest, response *resource.ImportStateResponse,
) {
	common.ImportState(ctx, "key", request, response)
}
