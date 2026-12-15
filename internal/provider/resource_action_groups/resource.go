// Package resource_action_groups implements permitio_resource_action_group, a named
// group of a resource's actions that a role grants as one permission.
package resource_action_groups

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/hashicorp/terraform-plugin-framework-jsontypes/jsontypes"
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
	_ resource.Resource                = &ActionGroupResource{}
	_ resource.ResourceWithConfigure   = &ActionGroupResource{}
	_ resource.ResourceWithImportState = &ActionGroupResource{}
)

// objectType names an action group in diagnostics.
const objectType = "resource action group"

func NewActionGroupResource() resource.Resource {
	return &ActionGroupResource{}
}

// ActionGroupResource is permitio_resource_action_group.
type ActionGroupResource struct {
	client actionGroupClient
}

func (r *ActionGroupResource) Configure(ctx context.Context, request resource.ConfigureRequest,
	response *resource.ConfigureResponse,
) {
	data := providerdata.Configure(ctx, request, response)
	if data == nil {
		return
	}
	r.client = actionGroupClient{api: data.API}
}

func (r *ActionGroupResource) Metadata(_ context.Context, request resource.MetadataRequest,
	response *resource.MetadataResponse,
) {
	response.TypeName = request.ProviderTypeName + "_resource_action_group"
}

func (r *ActionGroupResource) Schema(_ context.Context, _ resource.SchemaRequest,
	response *resource.SchemaResponse,
) {
	computedID := func(description string) schema.StringAttribute {
		return schema.StringAttribute{
			MarkdownDescription: description,
			Computed:            true,
			PlanModifiers: []planmodifier.String{
				stringplanmodifier.UseNonNullStateForUnknown(),
			},
		}
	}
	response.Schema = schema.Schema{
		MarkdownDescription: "Manages an action group of a Permit.io resource: a named set " +
			"of the resource's actions that a role grants as one permission. A role " +
			"lists the group by its key in `permissions`, as it lists an action: " +
			"`editors` on a role of the resource, `document:editors` on a top-level " +
			"role. Permit does not delete a group that a role still grants, so set the " +
			"role's permissions from the group's `key` attribute: Terraform then creates " +
			"the group before the role and removes the grant before it deletes the " +
			"group. See [the documentation](https://api.permit.io/v2/redoc#tag/" +
			"Resource-Action-Groups) for more information.",
		Attributes: map[string]schema.Attribute{
			"id":              computedID("The ID Permit assigns to the action group."),
			"organization_id": computedID("The ID of the organization the group is in."),
			"project_id":      computedID("The ID of the project the group is in."),
			"environment_id":  computedID("The ID of the environment the group is in."),
			"resource_id":     computedID("The ID of the resource the group belongs to."),
			"resource": schema.StringAttribute{
				MarkdownDescription: "The key of the resource the group belongs to, such " +
					"as `document`. " + common.KeyOnlyNote + " Changing it replaces " +
					"the group.",
				Required: true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
				Validators: []validator.String{common.KeyNotID("permitio_resource")},
			},
			"key": schema.StringAttribute{
				MarkdownDescription: "The key that identifies the group in its resource, " +
					"and that roles list in their permissions. It holds letters, digits, " +
					"`-` and `_`, and cannot be the key of an action of the resource. " +
					"Changing it replaces the group; when a role grants the group, set " +
					"`create_before_destroy` in the group's `lifecycle` block, so that " +
					"Terraform moves the grant to the new group before it deletes the " +
					"old one.",
				Required: true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "The name of the group.",
				Required:            true,
			},
			"description": schema.StringAttribute{
				MarkdownDescription: "A description of the group. Removing it clears the " +
					"description in Permit.",
				Optional: true,
			},
			"actions": schema.SetAttribute{
				MarkdownDescription: "The keys of the resource's actions that the group " +
					"holds, such as `[\"read\", \"write\"]`. An apply replaces the " +
					"group's actions in Permit with this set; `[]` leaves the group " +
					"empty.",
				ElementType: types.StringType,
				Required:    true,
			},
			"attributes": schema.StringAttribute{
				MarkdownDescription: "Arbitrary attributes of the group in JSON format. A " +
					"JSON object, such as `jsonencode({ tier = \"gold\" })`. Differences " +
					"in whitespace and key order from the object Permit returns do not " +
					"show as changes. Removing it clears the attributes in Permit.",
				Optional:   true,
				CustomType: jsontypes.NormalizedType{},
				Validators: []validator.String{common.JSONObject(
					"Invalid action group attributes",
					"attributes must be a JSON object, such as jsonencode({ tier = \"gold\" }) "+
						"returns, not %s. Leave the argument out for a group without "+
						"attributes.")},
			},
		},
	}
}

func (r *ActionGroupResource) Create(ctx context.Context, request resource.CreateRequest,
	response *resource.CreateResponse,
) {
	var plan actionGroupModel
	response.Diagnostics.Append(request.Plan.Get(ctx, &plan)...)
	if response.Diagnostics.HasError() {
		return
	}

	created, err := r.client.create(ctx, plan)
	if err != nil {
		response.Diagnostics.AddError("Unable to create "+objectType,
			createErrorDetail(plan, err))
		return
	}

	response.Diagnostics.Append(response.State.Set(ctx, created)...)
}

func (r *ActionGroupResource) Read(ctx context.Context, request resource.ReadRequest,
	response *resource.ReadResponse,
) {
	var state actionGroupModel
	response.Diagnostics.Append(request.State.Get(ctx, &state)...)
	if response.Diagnostics.HasError() {
		return
	}

	read, err := r.client.read(ctx, state.Resource.ValueString(), state.Key.ValueString(),
		state.Attributes)
	if err != nil {
		if common.IsNotFoundErr(err) {
			response.State.RemoveResource(ctx)
			return
		}
		response.Diagnostics.AddError("Unable to read "+objectType,
			common.APIErrorDetail("read", objectType, groupID(state), err))
		return
	}

	response.Diagnostics.Append(response.State.Set(ctx, read)...)
}

func (r *ActionGroupResource) Update(ctx context.Context, request resource.UpdateRequest,
	response *resource.UpdateResponse,
) {
	var plan actionGroupModel
	response.Diagnostics.Append(request.Plan.Get(ctx, &plan)...)
	if response.Diagnostics.HasError() {
		return
	}

	updated, err := r.client.update(ctx, plan)
	if err != nil {
		response.Diagnostics.AddError("Unable to update "+objectType,
			common.APIErrorDetail("update", objectType, groupID(plan), err))
		return
	}

	response.Diagnostics.Append(response.State.Set(ctx, updated)...)
}

func (r *ActionGroupResource) Delete(ctx context.Context, request resource.DeleteRequest,
	response *resource.DeleteResponse,
) {
	var state actionGroupModel
	response.Diagnostics.Append(request.State.Get(ctx, &state)...)
	if response.Diagnostics.HasError() {
		return
	}

	err := r.client.delete(ctx, state.Resource.ValueString(), state.Key.ValueString())
	if err != nil && !common.IsNotFoundErr(err) {
		response.Diagnostics.AddError("Unable to delete "+objectType,
			deleteErrorDetail(state, err))
		return
	}
}

// ImportState imports an action group by its resource's key and its own key.
func (r *ActionGroupResource) ImportState(ctx context.Context,
	request resource.ImportStateRequest, response *resource.ImportStateResponse,
) {
	common.ImportState(ctx, "resource:key", request, response)
}

// createErrorDetail returns the detail of the error of a failed create. On a 409 it
// adds the import command: the resource may already have a group with the key. A
// 409 can also mean that the resource has an action with the key, so it says may.
func createErrorDetail(plan actionGroupModel, err error) string {
	detail := common.APIErrorDetail("create", objectType, groupID(plan), err)
	if apiStatus(err) != http.StatusConflict {
		return detail
	}
	return detail + fmt.Sprintf("\n\nThe resource %q may already have an action group "+
		"with the key %q. To manage it with Terraform, import it instead of creating it, "+
		"with an import block or with:\n\n  terraform import "+
		"permitio_resource_action_group.<name> %q\n\nOr the resource has an action with "+
		"this key, which a group cannot share.", plan.Resource.ValueString(),
		plan.Key.ValueString(), groupID(plan))
}

// deleteErrorDetail returns the detail of the error of a failed delete. When the
// API refused the delete with a client error other than one about the API key, it
// adds what to do when a role still grants the group, which Permit does not delete;
// which status the API answers then is unconfirmed. Delete never passes a 404.
func deleteErrorDetail(state actionGroupModel, err error) string {
	detail := common.APIErrorDetail("delete", objectType, groupID(state), err)
	status := apiStatus(err)
	clientError := status >= http.StatusBadRequest && status < http.StatusInternalServerError
	if !clientError || status == http.StatusUnauthorized || status == http.StatusForbidden {
		return detail
	}
	return detail + "\n\nPermit does not delete an action group that a role still " +
		"grants. If a role grants it, remove the group's key from the permissions of " +
		"every role that grants it first. When the roles are in the same configuration, " +
		"set their permissions from the group's key attribute, such as " +
		"permitio_resource_action_group.editors.key, so that Terraform updates or " +
		"destroys the roles before it deletes the group."
}

// apiStatus returns the status of the API's answer that err holds, or 0 when err
// holds none, such as a network error.
func apiStatus(err error) int {
	var statusErr *common.APIStatusError
	if !errors.As(err, &statusErr) {
		return 0
	}
	return statusErr.StatusCode()
}

// groupID names an action group in diagnostics the way its import ID does, as
// resource:key.
func groupID(model actionGroupModel) string {
	return model.Resource.ValueString() + ":" + model.Key.ValueString()
}
