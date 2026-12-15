package groups

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/common"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/providerdata"
)

// Ensure the implementation satisfies the expected interfaces.
var (
	_ resource.Resource                = &NestingResource{}
	_ resource.ResourceWithConfigure   = &NestingResource{}
	_ resource.ResourceWithImportState = &NestingResource{}
)

// nestingObjectType names a group nesting in diagnostics.
const nestingObjectType = "group nesting"

// nestingImportFormat is the format of a group nesting's import ID, which is also
// its id.
const nestingImportFormat = "parent_group:child_group"

func NewNestingResource() resource.Resource {
	return &NestingResource{}
}

// NestingResource is permitio_group_nesting.
type NestingResource struct {
	client groupClient
}

func (r *NestingResource) Configure(ctx context.Context, request resource.ConfigureRequest,
	response *resource.ConfigureResponse,
) {
	data := providerdata.Configure(ctx, request, response)
	if data == nil {
		return
	}
	r.client = groupClient{api: data.API}
}

func (r *NestingResource) Metadata(_ context.Context, request resource.MetadataRequest,
	response *resource.MetadataResponse,
) {
	response.TypeName = request.ProviderTypeName + "_group_nesting"
}

func (r *NestingResource) Schema(_ context.Context, _ resource.SchemaRequest,
	response *resource.SchemaResponse,
) {
	// group returns the schema of the parent or the child group.
	group := func(role, example string) schema.StringAttribute {
		return schema.StringAttribute{
			MarkdownDescription: fmt.Sprintf("The key of the %s group, such as "+
				"`permitio_group.%s.key`. Permit takes the key as that of a group of the "+
				"resource type `group`, so the group must be of that type. %s Changing it "+
				"replaces the nesting.", role, example, common.UseKeyNote),
			Required:      true,
			PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
		}
	}
	response.Schema = schema.Schema{
		MarkdownDescription: "Manages the nesting of one Permit.io group in another, " +
			"both of the resource type `group`. Permit makes the members of " +
			"`parent_group` members of `child_group`, so that they get the roles " +
			"assigned to `child_group`. A change to either argument replaces the " +
			"nesting. Creating a nesting that Permit already holds fails; import it " +
			"instead. See [the documentation](https://api.permit.io/v2/redoc#tag/Groups) " +
			"for more information.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "The nesting's import ID, `parent_group:child_group`.",
				Computed:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseNonNullStateForUnknown(),
				},
			},
			"parent_group": group("parent", "engineering"),
			"child_group":  group("child", "platform"),
		},
	}
}

// Create makes child_group a child of parent_group, unless Permit already holds
// the nesting: it lists the parent's children first and fails with the import
// command when the child is among them. The API answers 409 to a PUT for a nesting
// that exists, which after that check can mean that the HTTP client retried a PUT
// that the API had applied, so a 409 after which the parent lists the child counts
// as created.
func (r *NestingResource) Create(ctx context.Context, request resource.CreateRequest,
	response *resource.CreateResponse,
) {
	var plan nestingModel
	response.Diagnostics.Append(request.Plan.Get(ctx, &plan)...)
	if response.Diagnostics.HasError() {
		return
	}

	parent, child, id := plan.ParentGroup.ValueString(), plan.ChildGroup.ValueString(),
		nestingID(plan)
	found, err := r.client.findChild(ctx, parent, child)
	if err != nil {
		response.Diagnostics.AddError("Unable to create "+nestingObjectType,
			common.APIErrorDetail("create", nestingObjectType, id, err))
		return
	}
	if found {
		response.Diagnostics.AddError("Group nesting already exists",
			fmt.Sprintf("Group %q is already a child of group %q in Permit. To manage the "+
				"nesting with Terraform, import it instead of creating it, with an import "+
				"block or with:\n\n  terraform import permitio_group_nesting.<name> %q",
				child, parent, id))
		return
	}
	err = r.client.addChild(ctx, parent, child)
	if err != nil && !r.createdDespite(ctx, plan, err) {
		response.Diagnostics.AddError("Unable to create "+nestingObjectType,
			common.APIErrorDetail("create", nestingObjectType, id, err))
		return
	}

	plan.Id = types.StringValue(id)
	response.Diagnostics.Append(response.State.Set(ctx, plan)...)
}

// createdDespite reports whether the nesting in plan exists although the request
// that creates it failed with err: a 409 after which the parent lists the child.
func (r *NestingResource) createdDespite(ctx context.Context, plan nestingModel,
	err error,
) bool {
	var statusErr *common.APIStatusError
	if !errors.As(err, &statusErr) || statusErr.StatusCode() != http.StatusConflict {
		return false
	}
	found, findErr := r.client.findChild(ctx, plan.ParentGroup.ValueString(),
		plan.ChildGroup.ValueString())
	return findErr == nil && found
}

// Read refreshes the nesting, which it looks for among the parent's children. A
// nesting that is not found, or whose parent is not, is removed from the state.
func (r *NestingResource) Read(ctx context.Context, request resource.ReadRequest,
	response *resource.ReadResponse,
) {
	var state nestingModel
	response.Diagnostics.Append(request.State.Get(ctx, &state)...)
	if response.Diagnostics.HasError() {
		return
	}

	parent, child := state.ParentGroup.ValueString(), state.ChildGroup.ValueString()
	found, err := r.client.findChild(ctx, parent, child)
	if common.IsNotFoundErr(err) || err == nil && !found {
		response.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		response.Diagnostics.AddError("Unable to read "+nestingObjectType,
			common.APIErrorDetail("read", nestingObjectType, nestingID(state), err))
		return
	}

	state.Id = types.StringValue(nestingID(state))
	response.Diagnostics.Append(response.State.Set(ctx, state)...)
}

func (r *NestingResource) Update(_ context.Context, _ resource.UpdateRequest,
	response *resource.UpdateResponse,
) {
	common.AddReplaceOnlyUpdateError(&response.Diagnostics, nestingObjectType)
}

// Delete undoes the nesting. A parent that is gone, which the API answers with
// 404, counts as done. The status the API answers for a link that is gone while
// both groups exist is not confirmed, so on any other error Delete lists the
// parent's children, and a link that is not among them counts as done.
func (r *NestingResource) Delete(ctx context.Context, request resource.DeleteRequest,
	response *resource.DeleteResponse,
) {
	var state nestingModel
	response.Diagnostics.Append(request.State.Get(ctx, &state)...)
	if response.Diagnostics.HasError() {
		return
	}

	parent, child := state.ParentGroup.ValueString(), state.ChildGroup.ValueString()
	err := r.client.removeChild(ctx, parent, child)
	if err == nil || common.IsNotFoundErr(err) {
		return
	}
	found, findErr := r.client.findChild(ctx, parent, child)
	if findErr == nil && !found {
		return
	}
	detail := common.APIErrorDetail("delete", nestingObjectType, nestingID(state), err)
	if findErr != nil {
		detail += "\n\nListing the children of the parent group to check whether the " +
			"nesting is gone also failed: " + findErr.Error()
	}
	response.Diagnostics.AddError("Unable to delete "+nestingObjectType, detail)
}

// ImportState imports a nesting by the parent's key and the child's key.
func (r *NestingResource) ImportState(ctx context.Context,
	request resource.ImportStateRequest, response *resource.ImportStateResponse,
) {
	common.ImportState(ctx, nestingImportFormat, request, response)
}

// nestingID returns the import ID of the nesting in model.
func nestingID(model nestingModel) string {
	return model.ParentGroup.ValueString() + ":" + model.ChildGroup.ValueString()
}
