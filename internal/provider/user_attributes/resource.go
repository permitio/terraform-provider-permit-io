package user_attributes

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
	_ resource.Resource                = &UserAttributeResource{}
	_ resource.ResourceWithConfigure   = &UserAttributeResource{}
	_ resource.ResourceWithImportState = &UserAttributeResource{}
)

func NewUserAttributeResource() resource.Resource {
	return &UserAttributeResource{}
}

type UserAttributeResource struct {
	client userAttributesClient
}

func (c *UserAttributeResource) Metadata(_ context.Context, request resource.MetadataRequest, response *resource.MetadataResponse) {
	response.TypeName = request.ProviderTypeName + "_user_attribute"
}

func (c *UserAttributeResource) Configure(ctx context.Context, request resource.ConfigureRequest, response *resource.ConfigureResponse) {
	data := providerdata.Configure(ctx, request, response)
	if data == nil {
		return
	}
	c.client = userAttributesClient{client: data.Client}
}

// Schema defines the schema for the user attribute resource.
func (c *UserAttributeResource) Schema(_ context.Context, _ resource.SchemaRequest, response *resource.SchemaResponse) {
	attributes := common.CreateBaseResourceSchema()

	// User attributes does not have a name attribute
	delete(attributes, "name")

	attributes["resource_id"] = schema.StringAttribute{
		Computed:            true,
		MarkdownDescription: "The ID of the User resource",
	}
	attributes["resource_key"] = schema.StringAttribute{
		Computed:            true,
		MarkdownDescription: "The key of the User resource, will always be `__user`",
	}
	attributes["key"] = schema.StringAttribute{
		Required:            true,
		MarkdownDescription: "The key of the attribute. Changing it replaces the attribute.",
		PlanModifiers: []planmodifier.String{
			stringplanmodifier.RequiresReplace(),
		},
	}
	attributes["type"] = schema.StringAttribute{
		Required: true,
		MarkdownDescription: "The type of the attribute: `bool`, `number`, `string`, " +
			"`time`, `array` or `json`.",
		Validators: []validator.String{
			common.AttributeTypeValidator{},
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
		MarkdownDescription: "See [the documentation](https://api.permit.io/v2/redoc#tag/User-Attributes/operation/create_user_attribute) for more information about User Attributes",
	}
}

func (c *UserAttributeResource) Create(ctx context.Context, request resource.CreateRequest, response *resource.CreateResponse) {
	var model userAttributeModel

	response.Diagnostics.Append(request.Plan.Get(ctx, &model)...)

	if response.Diagnostics.HasError() {
		return
	}

	reality, err := c.client.Create(ctx, model)

	if err != nil {
		response.Diagnostics.AddError(
			"Failed creating user attribute",
			common.APIErrorDetail("create", "user attribute", model.Key.ValueString(), err),
		)
		return
	}

	response.Diagnostics.Append(response.State.Set(ctx, reality)...)
}

func (c *UserAttributeResource) Read(ctx context.Context, request resource.ReadRequest, response *resource.ReadResponse) {
	var model userAttributeModel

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
			"Failed reading user attribute",
			common.APIErrorDetail("read", "user attribute", model.Key.ValueString(), err),
		)
		return
	}

	response.Diagnostics.Append(response.State.Set(ctx, reality)...)
}

func (c *UserAttributeResource) Update(ctx context.Context, request resource.UpdateRequest, response *resource.UpdateResponse) {
	var model userAttributeModel

	response.Diagnostics.Append(request.Plan.Get(ctx, &model)...)

	if response.Diagnostics.HasError() {
		return
	}

	reality, err := c.client.Update(ctx, model.Id.ValueString(), model)
	if err != nil {
		response.Diagnostics.AddError(
			"Failed updating user attribute",
			common.APIErrorDetail("update", "user attribute", model.Key.ValueString(), err),
		)
		return
	}

	response.Diagnostics.Append(response.State.Set(ctx, reality)...)
}

func (c *UserAttributeResource) Delete(ctx context.Context, request resource.DeleteRequest, response *resource.DeleteResponse) {
	var model userAttributeModel

	response.Diagnostics.Append(request.State.Get(ctx, &model)...)

	if response.Diagnostics.HasError() {
		return
	}

	err := c.client.Delete(ctx, model.Key.ValueString())

	if err != nil && !common.IsNotFoundErr(err) {
		response.Diagnostics.AddError(
			"Failed deleting user attribute",
			common.APIErrorDetail("delete", "user attribute", model.Key.ValueString(), err),
		)
		return
	}
}

// ImportState imports a user attribute by its key.
func (c *UserAttributeResource) ImportState(
	ctx context.Context, request resource.ImportStateRequest, response *resource.ImportStateResponse,
) {
	common.ImportState(ctx, "key", request, response)
}
