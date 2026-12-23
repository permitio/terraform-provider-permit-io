package roles

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-jsontypes/jsontypes"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/common"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/providerdata"
)

// Ensure the implementation satisfies the expected interfaces.
var (
	_ resource.Resource                = &RoleResource{}
	_ resource.ResourceWithConfigure   = &RoleResource{}
	_ resource.ResourceWithImportState = &RoleResource{}
)

func NewRoleResource() resource.Resource {
	return &RoleResource{}
}

type RoleResource struct {
	client roleClient
}

func (r *RoleResource) Configure(ctx context.Context, request resource.ConfigureRequest, response *resource.ConfigureResponse) {
	data := providerdata.Configure(ctx, request, response)
	if data == nil {
		return
	}
	r.client = roleClient{client: data.Client, api: data.API}
}

func (r *RoleResource) Metadata(_ context.Context, request resource.MetadataRequest, response *resource.MetadataResponse) {
	response.TypeName = request.ProviderTypeName + "_role"
}

func (r *RoleResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	attributes := common.CreateBaseResourceSchema()
	attributes["permissions"] = schema.SetAttribute{
		ElementType: types.StringType,
		MarkdownDescription: "The permissions the role grants: `resource_key:action_key` " +
			"pairs for a top-level role, such as `document:read`, and action keys of " +
			"`resource` for a resource role, such as `read`. An action group, such as a " +
			"`permitio_resource_action_group`, is listed by its key the same way: " +
			"`document:editors` on a top-level role, `editors` on a resource role. When " +
			"set, it is the role's full set of permissions: the apply removes any " +
			"permission or action group the role has in Permit that it doesn't list, " +
			"including one granted outside Terraform. Leaving it out keeps the " +
			"permissions the role has; set it to `[]` to remove them all.",
		Computed: true,
		Optional: true,
		PlanModifiers: []planmodifier.Set{
			setplanmodifier.UseNonNullStateForUnknown(),
		},
	}
	attributes["extends"] = schema.SetAttribute{
		MarkdownDescription: "list of role keys that define what roles this role extends. " +
			"In other words: this role will automatically inherit all the permissions of " +
			"the given roles in this list. Leaving it out keeps the roles it extends.",
		ElementType: types.StringType,
		PlanModifiers: []planmodifier.Set{
			setplanmodifier.UseNonNullStateForUnknown(),
		},
		Computed: true,
		Optional: true,
	}
	attributes["attributes"] = schema.StringAttribute{
		MarkdownDescription: "Arbitrary attributes of the role in JSON format. A JSON " +
			"object, such as `jsonencode({ tier = \"gold\" })`. Differences in whitespace " +
			"and key order from the object Permit returns do not show as changes. Leaving " +
			"the argument out keeps the attributes the role has in Permit, including ones " +
			"set outside Terraform; set it to `jsonencode({})` to clear them.",
		Optional:   true,
		Computed:   true,
		CustomType: jsontypes.NormalizedType{},
		PlanModifiers: []planmodifier.String{
			stringplanmodifier.UseStateForUnknown(),
		},
		Validators: []validator.String{common.JSONObject("Invalid role attributes",
			"attributes must be a JSON object, such as jsonencode({ tier = \"gold\" }) "+
				"returns, not %s. Set jsonencode({}) to clear the role's attributes.")},
	}
	attributes["resource"] = schema.StringAttribute{
		MarkdownDescription: "The key of the resource the role belongs to, for a resource " +
			"role. Leave it out for a top-level role. Changing it replaces the role.",
		Optional: true,
		PlanModifiers: []planmodifier.String{
			stringplanmodifier.RequiresReplace(),
		},
	}
	attributes["resource_id"] = schema.StringAttribute{
		MarkdownDescription: "The ID of the resource the role belongs to, or null for a " +
			"top-level role.",
		Computed: true,
	}

	resp.Schema = schema.Schema{
		Attributes: attributes,
		MarkdownDescription: "Manages a role: a top-level role, or with `resource` a role on " +
			"that resource. An environment can already have the top-level roles `admin`, " +
			"`editor` and `viewer`: Permit creates them where [default roles]" +
			"(https://docs.permit.io/manage-your-account/creating-environments/" +
			"#default-role-creation) are turned on. Creating a role that already exists in " +
			"Permit fails; import the role instead. See [the documentation]" +
			"(https://api.permit.io/v2/redoc#tag/Roles/operation/create_role) for more " +
			"information about roles.\n You can also " +
			"read about Resource Roles [here](https://api.permit.io/v2/redoc#tag/" +
			"Resource-Roles/operation/create_resource_role).",
	}
}

func (r *RoleResource) Create(ctx context.Context, request resource.CreateRequest, response *resource.CreateResponse) {
	var plan roleModel

	response.Diagnostics.Append(request.Plan.Get(ctx, &plan)...)

	if response.Diagnostics.HasError() {
		return
	}

	roleRead, err := r.client.Create(ctx, plan)

	if err != nil {
		response.Diagnostics.AddError(
			"Unable to create role",
			common.APIErrorDetail("create", "role", roleID(plan), err),
		)
		return
	}

	response.Diagnostics.Append(response.State.Set(ctx, roleRead)...)
}

func (r *RoleResource) Read(ctx context.Context, request resource.ReadRequest, response *resource.ReadResponse) {
	var model roleModel

	response.Diagnostics.Append(request.State.Get(ctx, &model)...)

	if response.Diagnostics.HasError() {
		return
	}

	roleRead, err := r.client.Read(ctx, model)

	if err != nil {
		if common.IsNotFoundErr(err) {
			response.State.RemoveResource(ctx)
			return
		}
		response.Diagnostics.AddError(
			"Unable to read role",
			common.APIErrorDetail("read", "role", roleID(model), err),
		)
		return
	}

	response.Diagnostics.Append(response.State.Set(ctx, &roleRead)...)
}

func (r *RoleResource) Update(ctx context.Context, request resource.UpdateRequest, response *resource.UpdateResponse) {
	var plan, config roleModel

	response.Diagnostics.Append(request.Plan.Get(ctx, &plan)...)
	response.Diagnostics.Append(request.Config.Get(ctx, &config)...)

	if response.Diagnostics.HasError() {
		return
	}

	configured := configuredSets{
		permissions: !config.Permissions.IsNull(),
		extends:     !config.Extends.IsNull(),
	}
	roleRead, err := r.client.Update(ctx, plan, configured)

	if err != nil {
		response.Diagnostics.AddError(
			"Unable to update role",
			common.APIErrorDetail("update", "role", roleID(plan), err),
		)
		return
	}

	// For a set the configuration leaves out, the plan holds the set from the prior
	// state, and Permit may have changed it since. The state keeps the planned set,
	// as Terraform requires, and the next refresh reads what Permit has.
	if !configured.permissions && !plan.Permissions.IsUnknown() {
		roleRead.Permissions = plan.Permissions
	}
	if !configured.extends && !plan.Extends.IsUnknown() {
		roleRead.Extends = plan.Extends
	}

	response.Diagnostics.Append(response.State.Set(ctx, roleRead)...)
}

func (r *RoleResource) Delete(ctx context.Context, request resource.DeleteRequest, response *resource.DeleteResponse) {
	var model roleModel
	response.Diagnostics.Append(request.State.Get(ctx, &model)...)

	if response.Diagnostics.HasError() {
		return
	}

	err := r.client.Delete(ctx, model.Key.ValueString(), model.Resource.ValueStringPointer())

	if err != nil && !common.IsNotFoundErr(err) {
		response.Diagnostics.AddError(
			"Unable to delete role",
			common.APIErrorDetail("delete", "role", roleID(model), err),
		)
		return
	}
}

// roleID names a role the way its import ID does: "resource_key:role_key" for a
// role of a resource and "role_key" for a top-level role.
func roleID(model roleModel) string {
	if model.Resource.ValueString() == "" {
		return model.Key.ValueString()
	}
	return model.Resource.ValueString() + ":" + model.Key.ValueString()
}

// ImportState implements resource.ResourceWithImportState.
func (r *RoleResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	// Import format:
	// - Top-level role: "role_key"
	// - Resource-level role: "resource_key:role_key"

	idParts := strings.Split(req.ID, ":")

	switch len(idParts) {
	case 1:
		// Top-level role
		roleKey := strings.TrimSpace(idParts[0])
		if roleKey == "" {
			resp.Diagnostics.AddError(
				"Invalid Import ID Format",
				"Role key cannot be empty.\n\n"+
					"Examples:\n"+
					"  Top-level role:     terraform import permitio_role.admin \"admin\"\n"+
					"  Resource-level role: terraform import permitio_role.editor \"document:editor\"",
			)
			return
		}
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("key"), roleKey)...)

	case 2:
		// Resource-level role
		resourceKey := strings.TrimSpace(idParts[0])
		roleKey := strings.TrimSpace(idParts[1])

		if resourceKey == "" || roleKey == "" {
			resp.Diagnostics.AddError(
				"Invalid Import ID Format",
				fmt.Sprintf("Both resource_key and role_key must be non-empty.\n\n"+
					"Got: resource_key='%s', role_key='%s'\n\n"+
					"Example: terraform import permitio_role.editor \"document:editor\"",
					resourceKey, roleKey),
			)
			return
		}

		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("resource"), resourceKey)...)
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("key"), roleKey)...)

	default:
		resp.Diagnostics.AddError(
			"Invalid Import ID Format",
			fmt.Sprintf("Expected format: 'role_key' for top-level roles or 'resource_key:role_key' for resource-level roles. Got %d colons, expected 0 or 1.\n\n"+
				"Examples:\n"+
				"  Top-level role:     terraform import permitio_role.admin \"admin\"\n"+
				"  Resource-level role: terraform import permitio_role.editor \"document:editor\"",
				len(idParts)-1),
		)
		return
	}
}
