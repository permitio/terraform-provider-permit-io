package group_resource_instance_role_assignments

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/common"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/providerdata"
)

var (
	_ resource.Resource                = &GroupResourceInstanceRoleAssignmentResource{}
	_ resource.ResourceWithConfigure   = &GroupResourceInstanceRoleAssignmentResource{}
	_ resource.ResourceWithImportState = &GroupResourceInstanceRoleAssignmentResource{}
)

func NewGroupResourceInstanceRoleAssignmentResource() resource.Resource {
	return &GroupResourceInstanceRoleAssignmentResource{}
}

type GroupResourceInstanceRoleAssignmentResource struct {
	client groupResourceInstanceRoleAssignmentClient
}

func (r *GroupResourceInstanceRoleAssignmentResource) Configure(
	ctx context.Context, request resource.ConfigureRequest, response *resource.ConfigureResponse,
) {
	data := providerdata.Configure(ctx, request, response)
	if data == nil {
		return
	}
	// The requests go through the provider's own connection, not through the SDK,
	// except the tenant read of an import.
	r.client = groupResourceInstanceRoleAssignmentClient{api: data.API, client: data.Client}
}

func (r *GroupResourceInstanceRoleAssignmentResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_group_resource_instance_role_assignment"
}

func (r *GroupResourceInstanceRoleAssignmentResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Assigns a role to a group on a specific resource instance within a tenant. " +
			"This uses the Permit.io Groups API to manage group-level permissions on resource instances. " +
			"For user-specific assignments, use `permitio_resource_instance_role_assignment` " +
			"instead. Every argument forces replacement: changing one removes the assignment and " +
			"creates a new one.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "The key of the group, the same as `group`.",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseNonNullStateForUnknown(),
				},
			},
			"group": schema.StringAttribute{
				Required: true,
				MarkdownDescription: "The key of the group to assign the role to, such " +
					"as `permitio_group.engineering.key`. Use the key, not the ID. Permit " +
					"takes the key as that of a group of the resource type `group`, so the " +
					"group must be of that type.",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"role": schema.StringAttribute{
				Required: true,
				MarkdownDescription: "The key of the role to assign, a role of `resource`. " +
					common.KeyOnlyNote,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
				Validators: []validator.String{common.KeyNotID("permitio_role")},
			},
			"resource": schema.StringAttribute{
				Required: true,
				MarkdownDescription: "The key of the resource the instance belongs to, such as " +
					"`document`. " + common.KeyOnlyNote,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
				Validators: []validator.String{common.KeyNotID("permitio_resource")},
			},
			"resource_instance": schema.StringAttribute{
				Required: true,
				MarkdownDescription: "The key of the resource instance, such as `handbook`. " +
					common.UseKeyNote,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"tenant": schema.StringAttribute{
				Required: true,
				MarkdownDescription: "The key of the group's tenant. Use the key, not the ID. " +
					"Permit keeps a group's roles in the group's tenant, whatever tenant the " +
					"assignment names. Permit does not return the tenant of a group's role, so " +
					"a refresh cannot check it, but an import fails when it is not the group's " +
					"tenant, and an import by the tenant's ID stores its key. When Permit " +
					"answers the removal of the assignment with not found, the destroy fails " +
					"if the group still has the role.",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
		},
	}
}

func (r *GroupResourceInstanceRoleAssignmentResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan GroupResourceInstanceRoleAssignmentModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if err := r.client.Create(ctx, &plan); err != nil {
		resp.Diagnostics.AddError(
			"Unable to create group resource instance role assignment",
			common.APIErrorDetail("create", "group resource instance role assignment",
				assignmentID(plan), err),
		)
		return
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *GroupResourceInstanceRoleAssignmentResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data GroupResourceInstanceRoleAssignmentModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	state, err := r.client.Read(ctx, data)
	if err != nil {
		if common.IsNotFoundErr(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError(
			"Unable to read group resource instance role assignment",
			common.APIErrorDetail("read", "group resource instance role assignment",
				assignmentID(data), err),
		)
		return
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *GroupResourceInstanceRoleAssignmentResource) Update(
	_ context.Context, _ resource.UpdateRequest, resp *resource.UpdateResponse,
) {
	common.AddReplaceOnlyUpdateError(&resp.Diagnostics, "group resource instance role assignment")
}

func (r *GroupResourceInstanceRoleAssignmentResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state GroupResourceInstanceRoleAssignmentModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	err := r.client.Delete(ctx, &state)
	if common.IsNotFoundErr(err) {
		err = r.client.confirmRemoved(ctx, state)
	}
	if err != nil {
		resp.Diagnostics.AddError(
			"Error deleting group resource instance role assignment",
			common.APIErrorDetail("delete", "group resource instance role assignment",
				assignmentID(state), err),
		)
		return
	}
}

// assignmentID names an assignment in error messages the way its import ID does,
// as group:role:resource:resource_instance:tenant.
func assignmentID(model GroupResourceInstanceRoleAssignmentModel) string {
	return strings.Join([]string{
		model.Group.ValueString(), model.Role.ValueString(), model.Resource.ValueString(),
		model.ResourceInstance.ValueString(), model.Tenant.ValueString(),
	}, ":")
}

// ImportState imports an assignment by the keys of its group, role, resource,
// resource instance and tenant. Permit keeps a group's roles in the group's tenant,
// whatever tenant a request names, and does not return the tenant of a role, so
// the import fails when the tenant is not the group's: Read cannot tell. An import
// that names the group's tenant by ID stores its key, which the configuration
// names, so the next plan does not replace the assignment. When the group does not
// exist, Read finds no assignment and Terraform reports that there is nothing to
// import.
func (r *GroupResourceInstanceRoleAssignmentResource) ImportState(
	ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse,
) {
	common.ImportState(ctx, "group:role:resource:resource_instance:tenant", req, resp)
	if resp.Diagnostics.HasError() {
		return
	}
	var data GroupResourceInstanceRoleAssignmentModel
	resp.Diagnostics.Append(resp.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	group, tenant := data.Group.ValueString(), data.Tenant.ValueString()

	groupTenant, err := r.client.groupTenant(ctx, group)
	if common.IsNotFoundErr(err) {
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Unable to import group resource instance role assignment",
			common.APIErrorDetail("read", "group", group, err))
		return
	}
	key, same, err := r.client.groupTenantKey(ctx, tenant, groupTenant)
	if err != nil {
		resp.Diagnostics.AddError("Unable to import group resource instance role assignment",
			common.APIErrorDetail("read", "tenant", tenant, err))
		return
	}
	if same {
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("tenant"), key)...)
		return
	}
	data.Tenant = types.StringValue(groupTenant)
	resp.Diagnostics.AddAttributeError(path.Root("tenant"),
		"Tenant is not the group's tenant",
		fmt.Sprintf("The import ID %q names tenant %q, but group %q belongs to tenant "+
			"%q. Permit keeps a group's roles in the group's tenant, whatever tenant the "+
			"assignment names. Import the assignment as %q, and set tenant to %q in "+
			"the configuration.", req.ID, tenant, group, groupTenant,
			assignmentID(data), groupTenant))
}
