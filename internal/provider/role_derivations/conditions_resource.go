package role_derivations

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/permitio/permit-golang/v2/models"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/common"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/providerdata"
)

// Ensure the implementation satisfies the expected interfaces.
var (
	_ resource.Resource                = &RoleDerivationConditionsResource{}
	_ resource.ResourceWithConfigure   = &RoleDerivationConditionsResource{}
	_ resource.ResourceWithImportState = &RoleDerivationConditionsResource{}
)

// conditionsObjectType names the conditions in diagnostics.
const conditionsObjectType = "role derivation conditions"

func NewRoleDerivationConditionsResource() resource.Resource {
	return &RoleDerivationConditionsResource{}
}

// RoleDerivationConditionsResource is permitio_role_derivation_conditions: the
// conditions under which the derivations that grant a resource role apply. Permit
// keeps them on the granted role, shared by all its derivations, so they are a
// resource of their own rather than arguments of permitio_role_derivation.
type RoleDerivationConditionsResource struct {
	client apiClient
}

func (r *RoleDerivationConditionsResource) Configure(ctx context.Context,
	request resource.ConfigureRequest, response *resource.ConfigureResponse,
) {
	data := providerdata.Configure(ctx, request, response)
	if data == nil {
		return
	}
	r.client = apiClient{client: data.Client}
}

func (r *RoleDerivationConditionsResource) Metadata(_ context.Context,
	request resource.MetadataRequest, response *resource.MetadataResponse,
) {
	response.TypeName = request.ProviderTypeName + "_role_derivation_conditions"
}

func (r *RoleDerivationConditionsResource) Schema(_ context.Context, _ resource.SchemaRequest,
	response *resource.SchemaResponse,
) {
	response.Schema = schema.Schema{
		MarkdownDescription: "Sets the conditions under which the role derivations that " +
			"grant a role apply. Permit keeps the conditions on the granted role, `role` " +
			"on `resource`, and applies them to every `permitio_role_derivation` whose " +
			"`resource` and `to_role` name that role, so a configuration sets them once " +
			"per role, with this resource. Permit keeps conditions only for a role that a " +
			"role derivation grants: list a `permitio_role_derivation` that grants the " +
			"role in `depends_on`, so that Terraform creates the derivation first and " +
			"destroys it after the conditions. Destroying this resource sets " +
			"`no_direct_roles_on_object` back to `false`, Permit's default. See [the " +
			"documentation](https://api.permit.io/v2/redoc#tag/Implicit-Grants/operation/" +
			"update_implicit_grants_conditions) for more information.",
		Attributes: map[string]schema.Attribute{
			"resource": schema.StringAttribute{
				MarkdownDescription: "The key of the resource that `role` belongs to: the " +
					"`resource` of the role derivations that grant it. " +
					common.KeyOnlyNote + " Changing it replaces the conditions.",
				Required: true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
				Validators: []validator.String{common.KeyNotID("permitio_resource")},
			},
			"role": schema.StringAttribute{
				MarkdownDescription: "The key of the role that the derivations grant: their " +
					"`to_role`. " + common.KeyOnlyNote + " Changing it replaces the " +
					"conditions.",
				Required: true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
				Validators: []validator.String{common.KeyNotID("permitio_role")},
			},
			"no_direct_roles_on_object": schema.BoolAttribute{
				MarkdownDescription: "When `true`, a user who has a role assigned directly " +
					"on an instance of `resource` does not get `role` on that instance " +
					"through a role derivation: the direct assignment takes precedence. " +
					"When `false`, Permit's default, the derivations grant `role` whether " +
					"or not the user has a direct role on the instance.",
				Required: true,
			},
		},
	}
}

func (r *RoleDerivationConditionsResource) Create(ctx context.Context,
	request resource.CreateRequest, response *resource.CreateResponse,
) {
	var plan conditionsModel
	response.Diagnostics.Append(request.Plan.Get(ctx, &plan)...)
	if response.Diagnostics.HasError() {
		return
	}

	created, ok := r.set(ctx, "create", plan, &response.Diagnostics)
	if !ok {
		return
	}

	response.Diagnostics.Append(response.State.Set(ctx, created)...)
}

func (r *RoleDerivationConditionsResource) Read(ctx context.Context,
	request resource.ReadRequest, response *resource.ReadResponse,
) {
	var state conditionsModel
	response.Diagnostics.Append(request.State.Get(ctx, &state)...)
	if response.Diagnostics.HasError() {
		return
	}

	settings, err := r.client.readConditions(ctx, state.Resource.ValueString(),
		state.Role.ValueString())
	if err != nil {
		if common.IsNotFoundErr(err) {
			response.State.RemoveResource(ctx)
			return
		}
		response.Diagnostics.AddError("Unable to read "+conditionsObjectType,
			common.APIErrorDetail("read", conditionsObjectType, conditionsID(state), err))
		return
	}
	// A role that no derivation has granted has no conditions: it was deleted and
	// created again outside Terraform.
	if settings == nil {
		response.State.RemoveResource(ctx)
		return
	}

	state.NoDirectRolesOnObject = types.BoolValue(settings.NoDirectRolesOnObject)
	response.Diagnostics.Append(response.State.Set(ctx, state)...)
}

func (r *RoleDerivationConditionsResource) Update(ctx context.Context,
	request resource.UpdateRequest, response *resource.UpdateResponse,
) {
	var plan conditionsModel
	response.Diagnostics.Append(request.Plan.Get(ctx, &plan)...)
	if response.Diagnostics.HasError() {
		return
	}

	updated, ok := r.set(ctx, "update", plan, &response.Diagnostics)
	if !ok {
		return
	}

	response.Diagnostics.Append(response.State.Set(ctx, updated)...)
}

// Delete sets the conditions back to the API's defaults. A role that is gone, or
// that no derivation grants since it was created again, has no conditions left to
// reset, so either counts as done.
func (r *RoleDerivationConditionsResource) Delete(ctx context.Context,
	request resource.DeleteRequest, response *resource.DeleteResponse,
) {
	var state conditionsModel
	response.Diagnostics.Append(request.State.Get(ctx, &state)...)
	if response.Diagnostics.HasError() {
		return
	}

	resourceKey, roleKey := state.Resource.ValueString(), state.Role.ValueString()
	_, err := r.client.putConditions(ctx, resourceKey, roleKey, models.DerivationSettings{})
	if err == nil || common.IsNotFoundErr(err) {
		return
	}
	settings, readErr := r.client.readConditions(ctx, resourceKey, roleKey)
	if common.IsNotFoundErr(readErr) || readErr == nil && settings == nil {
		return
	}
	detail := common.APIErrorDetail("delete", conditionsObjectType, conditionsID(state), err)
	if readErr != nil {
		detail += fmt.Sprintf("\n\nReading role %q of resource %q to check whether the "+
			"conditions are gone also failed: %s", roleKey, resourceKey,
			common.APIErrorDetail("read", conditionsObjectType, conditionsID(state), readErr))
	}
	response.Diagnostics.AddError("Unable to delete "+conditionsObjectType, detail)
}

// ImportState imports the conditions of a role by the keys of its resource and of
// the role, as resource:role.
func (r *RoleDerivationConditionsResource) ImportState(ctx context.Context,
	request resource.ImportStateRequest, response *resource.ImportStateResponse,
) {
	common.ImportState(ctx, "resource:role", request, response)
}

// set sets the planned conditions, for operation, which is "create" or "update",
// and returns them as the API returned them. The role must exist and a derivation
// must have granted it, since the API keeps no conditions for any other role; set
// checks that first, so that the error says what to do. It adds an error to diags
// and returns false when the conditions cannot be set.
func (r *RoleDerivationConditionsResource) set(ctx context.Context, operation string,
	plan conditionsModel, diags *diag.Diagnostics,
) (conditionsModel, bool) {
	summary := "Unable to " + operation + " " + conditionsObjectType
	resourceKey, roleKey := plan.Resource.ValueString(), plan.Role.ValueString()
	current, err := r.client.readConditions(ctx, resourceKey, roleKey)
	if err != nil {
		detail := common.APIErrorDetail(operation, conditionsObjectType, conditionsID(plan), err)
		if common.IsNotFoundErr(err) {
			detail += fmt.Sprintf("\n\nCheck that %q is a role of resource %q.",
				roleKey, resourceKey)
		}
		diags.AddError(summary, detail)
		return conditionsModel{}, false
	}
	if current == nil {
		diags.AddError(summary, noDerivationDetail(operation, plan))
		return conditionsModel{}, false
	}

	set, err := r.client.putConditions(ctx, resourceKey, roleKey, models.DerivationSettings{
		NoDirectRolesOnObject: plan.NoDirectRolesOnObject.ValueBool(),
	})
	if err != nil {
		diags.AddError(summary,
			common.APIErrorDetail(operation, conditionsObjectType, conditionsID(plan), err))
		return conditionsModel{}, false
	}
	return conditionsModel{
		Resource:              plan.Resource,
		Role:                  plan.Role,
		NoDirectRolesOnObject: types.BoolValue(set.NoDirectRolesOnObject),
	}, true
}

// noDerivationDetail returns the detail of the error for conditions on a role that
// no role derivation grants.
func noDerivationDetail(operation string, plan conditionsModel) string {
	return fmt.Sprintf("Unable to %[1]s %[2]s %[3]q: no role derivation grants role "+
		"%[4]q of resource %[5]q, and Permit keeps these conditions only for a role that "+
		"a role derivation grants.\n\nAdd a permitio_role_derivation with resource = "+
		"%[5]q and to_role = %[4]q, and list it in this resource's depends_on, so that "+
		"Terraform creates the derivation before it sets the conditions.",
		operation, conditionsObjectType, conditionsID(plan), plan.Role.ValueString(),
		plan.Resource.ValueString())
}
