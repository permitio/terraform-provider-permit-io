package groups

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/common"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/providerdata"
)

// Ensure the implementation satisfies the expected interfaces.
var (
	_ resource.Resource                = &MemberResource{}
	_ resource.ResourceWithConfigure   = &MemberResource{}
	_ resource.ResourceWithImportState = &MemberResource{}
)

// memberObjectType names a group member in diagnostics.
const memberObjectType = "group member"

// memberImportFormat is the format of a group member's import ID, which is also
// its id.
const memberImportFormat = "group:user"

func NewMemberResource() resource.Resource {
	return &MemberResource{}
}

// MemberResource is permitio_group_member.
type MemberResource struct {
	client groupClient
}

func (r *MemberResource) Configure(ctx context.Context, request resource.ConfigureRequest,
	response *resource.ConfigureResponse,
) {
	data := providerdata.Configure(ctx, request, response)
	if data == nil {
		return
	}
	r.client = groupClient{api: data.API}
}

func (r *MemberResource) Metadata(_ context.Context, request resource.MetadataRequest,
	response *resource.MetadataResponse,
) {
	response.TypeName = request.ProviderTypeName + "_group_member"
}

func (r *MemberResource) Schema(_ context.Context, _ resource.SchemaRequest,
	response *resource.SchemaResponse,
) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	response.Schema = schema.Schema{
		MarkdownDescription: "Manages a user's membership of a Permit.io group of the " +
			"resource type `group`: the user holds the group's `member` role in the " +
			"group's tenant, and with it the roles assigned to the group. A change to " +
			"either argument replaces the membership. Removing the membership removes " +
			"the user's `member` role on the group; when that was the user's last role " +
			"in the tenant, Permit also removes the user from the tenant. Creating a " +
			"membership that Permit already holds fails; import it instead. See " +
			"[the documentation](https://api.permit.io/v2/redoc#tag/Groups) for more " +
			"information.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "The membership's import ID, `group:user`.",
				Computed:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseNonNullStateForUnknown(),
				},
			},
			"group": schema.StringAttribute{
				MarkdownDescription: "The key of the group, such as " +
					"`permitio_group.engineering.key`. Permit takes the key as that of a " +
					"group of the resource type `group`, so the group must be of that " +
					"type. " + common.UseKeyNote + " Changing it replaces the membership.",
				Required:      true,
				PlanModifiers: replace,
			},
			"user": schema.StringAttribute{
				MarkdownDescription: "The key of the user, such as " +
					"`permitio_user.alice.key`, which is not `.` or `..`. " +
					common.UseKeyNote + " Changing it replaces the membership.",
				Required:      true,
				PlanModifiers: replace,
				// The key is a segment of the request path, where a dot segment would
				// name another path.
				Validators: []validator.String{stringvalidator.NoneOf(".", "..")},
			},
		},
	}
}

// Create adds the user to the group, unless Permit already holds the membership:
// the API answers success to a user who is a member, so this resource would take
// over a membership it did not create, and its destroy would remove it. The API
// requires the group's tenant in the request, so Create reads the group first.
// It walks the group's users once: a user that the walk misses is added by the
// PUT, which succeeds for a member too.
func (r *MemberResource) Create(ctx context.Context, request resource.CreateRequest,
	response *resource.CreateResponse,
) {
	var plan memberModel
	response.Diagnostics.Append(request.Plan.Get(ctx, &plan)...)
	if response.Diagnostics.HasError() {
		return
	}

	group, user, id := plan.Group.ValueString(), plan.User.ValueString(), memberID(plan)
	read, err := r.client.read(ctx, defaultResourceType, group)
	if err != nil {
		response.Diagnostics.AddError("Unable to create "+memberObjectType,
			groupReadDetail(group, user, err))
		return
	}
	found, err := r.client.hasMember(ctx, group, user)
	if err != nil {
		response.Diagnostics.AddError("Unable to create "+memberObjectType,
			common.APIErrorDetail("create", memberObjectType, id, err))
		return
	}
	if found {
		response.Diagnostics.AddError("Group member already exists",
			fmt.Sprintf("User %q is already a member of group %q in Permit, and this "+
				"resource does not take over a membership it did not create. Import it "+
				"to manage it here:\n\n  terraform import permitio_group_member.<name> "+
				"%q\n\nor remove the user from the group in Permit and apply again.",
				user, group, id))
		return
	}
	if err := r.client.addMember(ctx, group, user, read.Tenant); err != nil {
		response.Diagnostics.AddError("Unable to create "+memberObjectType,
			common.APIErrorDetail("create", memberObjectType, id, err))
		return
	}

	plan.Id = types.StringValue(id)
	response.Diagnostics.Append(response.State.Set(ctx, plan)...)
}

// groupReadDetail returns the detail of the error err of the read of the group
// with key group, which the request that adds user to the group or removes it
// needs: it must name the group's tenant.
func groupReadDetail(group, user string, err error) string {
	return common.APIErrorDetail("read", objectType, group, err) + fmt.Sprintf("\n\nThe "+
		"provider reads the group to send its tenant in the request for user %q.", user)
}

// Read refreshes the membership, which it looks for among the group's users. A
// membership that is not found, or whose group is not, is removed from the state.
func (r *MemberResource) Read(ctx context.Context, request resource.ReadRequest,
	response *resource.ReadResponse,
) {
	var state memberModel
	response.Diagnostics.Append(request.State.Get(ctx, &state)...)
	if response.Diagnostics.HasError() {
		return
	}

	found, err := r.client.findMember(ctx, state.Group.ValueString(), state.User.ValueString())
	if common.IsNotFoundErr(err) || err == nil && !found {
		response.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		response.Diagnostics.AddError("Unable to read "+memberObjectType,
			common.APIErrorDetail("read", memberObjectType, memberID(state), err))
		return
	}

	state.Id = types.StringValue(memberID(state))
	response.Diagnostics.Append(response.State.Set(ctx, state)...)
}

func (r *MemberResource) Update(_ context.Context, _ resource.UpdateRequest,
	response *resource.UpdateResponse,
) {
	common.AddReplaceOnlyUpdateError(&response.Diagnostics, memberObjectType)
}

// Delete removes the user from the group. A group that is gone took its members
// with it.
func (r *MemberResource) Delete(ctx context.Context, request resource.DeleteRequest,
	response *resource.DeleteResponse,
) {
	var state memberModel
	response.Diagnostics.Append(request.State.Get(ctx, &state)...)
	if response.Diagnostics.HasError() {
		return
	}

	group, user := state.Group.ValueString(), state.User.ValueString()
	read, err := r.client.read(ctx, defaultResourceType, group)
	if common.IsNotFoundErr(err) {
		return
	}
	if err != nil {
		response.Diagnostics.AddError("Unable to delete "+memberObjectType,
			groupReadDetail(group, user, err))
		return
	}
	err = r.client.removeMember(ctx, group, user, read.Tenant)
	if err != nil && !common.IsNotFoundErr(err) {
		response.Diagnostics.AddError("Unable to delete "+memberObjectType,
			common.APIErrorDetail("delete", memberObjectType, memberID(state), err))
		return
	}
}

// ImportState imports a membership by the group's key and the user's key.
func (r *MemberResource) ImportState(ctx context.Context,
	request resource.ImportStateRequest, response *resource.ImportStateResponse,
) {
	common.ImportState(ctx, memberImportFormat, request, response)
}

// memberID returns the import ID of the membership in model.
func memberID(model memberModel) string {
	return model.Group.ValueString() + ":" + model.User.ValueString()
}
