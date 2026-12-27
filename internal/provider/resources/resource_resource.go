package resources

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-jsontypes/jsontypes"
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
	_ resource.Resource                = &ResourceResource{}
	_ resource.ResourceWithConfigure   = &ResourceResource{}
	_ resource.ResourceWithImportState = &ResourceResource{}
)

// NewResourceResource is a helper function to simplify the provider implementation.
func NewResourceResource() resource.Resource {
	return &ResourceResource{}
}

// ResourceResource is the resource implementation.
type ResourceResource struct {
	ResourceClient
}

func (r *ResourceResource) Configure(ctx context.Context, request resource.ConfigureRequest, response *resource.ConfigureResponse) {
	data := providerdata.Configure(ctx, request, response)
	if data == nil {
		return
	}
	r.client = data.Client
	r.api = data.API
}

// Metadata returns the resource type name.
func (r *ResourceResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_resource"
}

// Schema defines the schema for the resource.
func (r *ResourceResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages a resource: a type of object that your application " +
			"protects, such as a document, with the actions users can take on it and the " +
			"attributes that policies can check. See [the documentation]" +
			"(https://api.permit.io/v2/redoc#tag/Resources/operation/create_resource) for more " +
			"information about resources.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Unique id of the resource",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseNonNullStateForUnknown(),
				},
			},
			"organization_id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Unique id of the organization that owns the resource",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseNonNullStateForUnknown(),
				},
			},
			"project_id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Unique id of the project that owns the resource",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseNonNullStateForUnknown(),
				},
			},
			"environment_id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Unique id of the environment that owns the resource",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseNonNullStateForUnknown(),
				},
			},
			"created_at": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Timestamp when the resource was created",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseNonNullStateForUnknown(),
				},
			},
			"updated_at": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Timestamp when the resource was last updated",
			},
			"key": schema.StringAttribute{
				Required: true,
				MarkdownDescription: "A URL-friendly name of the resource (i.e: slug). You " +
					"will be able to query later using this key instead of the id (UUID) of " +
					"the resource. Changing it replaces the resource.",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"name": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "The name of the resource",
			},
			"urn": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				MarkdownDescription: "The URN (Uniform Resource Name) of the resource",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseNonNullStateForUnknown(),
				},
			},
			"description": schema.StringAttribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "An optional longer description of what this resource " +
					"represents in your system. Leaving it out keeps the description the " +
					"resource has in Permit.",
			},
			"actions": schema.MapNestedAttribute{
				MarkdownDescription: "The actions users can take on the resource, by action " +
					"key, such as `read`. A top-level role grants one as the permission " +
					"`resource_key:action_key`, and a role on this resource as the action key.",
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"id": schema.StringAttribute{
							Computed:            true,
							MarkdownDescription: "The ID Permit assigns to the action.",
							PlanModifiers: []planmodifier.String{
								stringplanmodifier.UseNonNullStateForUnknown(),
							},
						},
						"name": schema.StringAttribute{
							Required:            true,
							MarkdownDescription: "The name of the action.",
						},
						"description": schema.StringAttribute{
							Optional: true,
							MarkdownDescription: "A description of the action. Removing " +
								"it clears the description in Permit.",
						},
						"attributes": schema.StringAttribute{
							Optional:   true,
							Computed:   true,
							CustomType: jsontypes.NormalizedType{},
							MarkdownDescription: "Arbitrary attributes of the action in " +
								"JSON format. A JSON object, such as `jsonencode({ " +
								"risk = \"high\" })`. Differences in whitespace and key " +
								"order from the object Permit returns do not show as " +
								"changes. Leaving the argument out keeps the " +
								"attributes the action has in Permit, including ones " +
								"set outside Terraform; set it to `jsonencode({})` to " +
								"clear them.",
							PlanModifiers: []planmodifier.String{
								stringplanmodifier.UseStateForUnknown(),
							},
							Validators: []validator.String{common.JSONObject(
								"Invalid action attributes",
								"attributes must be a JSON object, such as jsonencode({ "+
									"risk = \"high\" }) returns, not %s. Set "+
									"jsonencode({}) to clear the action's attributes.")},
						},
					},
				},
				Required: true,
			},
			"attributes": schema.MapNestedAttribute{
				MarkdownDescription: "Attributes that each resource of this type defines, and can " +
					"be used in your ABAC policies. Leaving the argument out clears the " +
					"resource's attributes in Permit, and leaving an attribute out removes it " +
					"from Permit. Removing an attribute also makes Permit delete the resource " +
					"sets whose conditions reference it.",
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"type": schema.StringAttribute{
							Required:            true,
							MarkdownDescription: common.AttributeTypeDescription,
							Validators: []validator.String{
								common.AttributeTypeValidator{},
							},
						},
						"description": schema.StringAttribute{
							Optional: true,
							MarkdownDescription: "A description of the attribute. Removing " +
								"it clears the description in Permit.",
						},
					},
				},
				Optional: true,
			},
			"type_attributes": schema.StringAttribute{
				Optional:   true,
				Computed:   true,
				CustomType: jsontypes.NormalizedType{},
				MarkdownDescription: "Arbitrary key and value pairs of the resource type " +
					"itself in JSON format, by which the Permit API can filter resources. " +
					"`attributes` defines what each object of this type has instead. A " +
					"JSON object, such as `jsonencode({ team = \"docs\" })`. Differences " +
					"in whitespace and key order from the object Permit returns do not " +
					"show as changes. Leaving the argument out keeps the type attributes " +
					"the resource has in Permit, including ones set outside Terraform; " +
					"set it to `jsonencode({})` to clear them.",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
				Validators: []validator.String{common.JSONObject(
					"Invalid resource type attributes",
					"type_attributes must be a JSON object, such as jsonencode({ "+
						"team = \"docs\" }) returns, not %s. Set jsonencode({}) to clear "+
						"the resource's type attributes.")},
			},
		},
	}
}

// Create creates the resource and sets the initial Terraform state.
func (r *ResourceResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var (
		resourcePlan ResourceModel
	)

	diags := req.Plan.Get(ctx, &resourcePlan)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.ResourceCreate(ctx, &resourcePlan); err != nil {
		resp.Diagnostics.AddError(
			"Unable to create resource",
			common.APIErrorDetail("create", "resource", resourcePlan.Key.ValueString(), err),
		)
		return
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, resourcePlan)...)
}

// Read refreshes the Terraform state with the latest data.
func (r *ResourceResource) Read(ctx context.Context, request resource.ReadRequest, response *resource.ReadResponse) {
	var data ResourceModel

	response.Diagnostics.Append(request.State.Get(ctx, &data)...)
	if response.Diagnostics.HasError() {
		return
	}

	state, err := r.ResourceRead(ctx, data)
	if err != nil {
		if common.IsNotFoundErr(err) {
			response.State.RemoveResource(ctx)
			return
		}
		response.Diagnostics.AddError(
			"Unable to Read Resource",
			common.APIErrorDetail("read", "resource", data.Key.ValueString(), err),
		)
		return
	}

	// Set state
	diags := response.State.Set(ctx, &state)
	response.Diagnostics.Append(diags...)
	if response.Diagnostics.HasError() {
		return
	}
}

// Update updates the resource and sets the updated Terraform state on success.
func (r *ResourceResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var (
		resourcePlan ResourceModel
		prior        ResourceModel
	)
	resp.Diagnostics.Append(req.Plan.Get(ctx, &resourcePlan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.ResourceUpdate(ctx, &resourcePlan, prior); err != nil {
		resp.Diagnostics.AddError(
			"Unable to update resource",
			common.APIErrorDetail("update", "resource", resourcePlan.Key.ValueString(), err),
		)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, resourcePlan)...)
}

// Delete deletes the resource and removes the Terraform state on success.
func (r *ResourceResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	// Retrieve values from state
	var state ResourceModel
	diags := req.State.Get(ctx, &state)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	err := r.client.Resources.Delete(ctx, state.Key.ValueString())
	if err != nil && !common.IsNotFoundErr(err) {
		resp.Diagnostics.AddError(
			"Error Deleting Resource",
			common.APIErrorDetail("delete", "resource", state.Key.ValueString(), err),
		)
		return
	}

}

// ImportState imports a resource by its key.
func (r *ResourceResource) ImportState(
	ctx context.Context, request resource.ImportStateRequest, response *resource.ImportStateResponse,
) {
	common.ImportState(ctx, "key", request, response)
}
