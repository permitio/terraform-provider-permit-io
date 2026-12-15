// Package groups implements permitio_group, a group of users that roles are
// assigned to as one, which Permit keeps as a resource instance of a group
// resource type; permitio_group_member, a user's membership of a group; and
// permitio_group_nesting, a group nested in another.
package groups

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/common"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/providerdata"
)

// Ensure the implementation satisfies the expected interfaces.
var (
	_ resource.Resource                = &GroupResource{}
	_ resource.ResourceWithConfigure   = &GroupResource{}
	_ resource.ResourceWithImportState = &GroupResource{}
)

// objectType names a group in diagnostics.
const objectType = "group"

// importFormat is the format of a group's import ID.
const importFormat = `"key" or "resource_type:key"`

func NewGroupResource() resource.Resource {
	return &GroupResource{}
}

// GroupResource is permitio_group.
type GroupResource struct {
	client groupClient
}

func (r *GroupResource) Configure(ctx context.Context, request resource.ConfigureRequest,
	response *resource.ConfigureResponse,
) {
	data := providerdata.Configure(ctx, request, response)
	if data == nil {
		return
	}
	r.client = groupClient{api: data.API}
}

func (r *GroupResource) Metadata(_ context.Context, request resource.MetadataRequest,
	response *resource.MetadataResponse,
) {
	response.TypeName = request.ProviderTypeName + "_group"
}

func (r *GroupResource) Schema(_ context.Context, _ resource.SchemaRequest,
	response *resource.SchemaResponse,
) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	response.Schema = schema.Schema{
		MarkdownDescription: "Manages a Permit.io group: a resource instance of a group " +
			"resource type, whose members hold the type's `member` role. Assign roles to " +
			"the group with `permitio_group_resource_instance_role_assignment`, setting its " +
			"`group` from this resource's `key`; that resource takes only groups of the " +
			"resource type `group`. Permit cannot change a group, so a change to any " +
			"argument replaces it, destroying the old group before it creates the new " +
			"one. Destroying or replacing a group also removes its members and its links " +
			"to parent and child groups in Permit.\n\n" +
			"Permit creates the group's resource type, and the type's `member` role, when " +
			"they do not exist, and deletes the `member` role when the last resource " +
			"instance of the type is deleted. When the configuration manages the type, set " +
			"`resource_type` from the `permitio_resource`'s key, so that Terraform creates " +
			"the type first. Leave the `member` role to Permit: when a `permitio_role` " +
			"manages it, destroying or replacing the last group of the type deletes that " +
			"role in Permit, and the next plan creates it again, or, when a new group has " +
			"added the role back without its permissions, updates it. See " +
			"[the documentation](https://api.permit.io/v2/redoc#tag/Groups) for more " +
			"information.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "The ID Permit assigns to the group's resource instance.",
				Computed:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseNonNullStateForUnknown(),
				},
			},
			"key": schema.StringAttribute{
				MarkdownDescription: "The key that identifies the group, the key of its " +
					"resource instance, such as `engineering`. It holds letters, digits, " +
					"`-` and `_`. Changing it replaces the group.",
				Required:      true,
				PlanModifiers: replace,
			},
			"tenant": schema.StringAttribute{
				MarkdownDescription: "The key of the tenant the group belongs to, which " +
					"must exist. " + common.UseKeyNote + " Changing it replaces the group.",
				Required:      true,
				PlanModifiers: replace,
			},
			"resource_type": schema.StringAttribute{
				MarkdownDescription: "The key of the group's resource type. Defaults to " +
					"`group`. " + common.KeyOnlyNote + " Changing it replaces the group.",
				Optional:      true,
				Computed:      true,
				Default:       stringdefault.StaticString(defaultResourceType),
				PlanModifiers: replace,
				Validators:    []validator.String{common.KeyNotID("permitio_resource")},
			},
		},
	}
}

func (r *GroupResource) Create(ctx context.Context, request resource.CreateRequest,
	response *resource.CreateResponse,
) {
	var plan groupModel
	response.Diagnostics.Append(request.Plan.Get(ctx, &plan)...)
	if response.Diagnostics.HasError() {
		return
	}

	key := plan.Key.ValueString()
	err := r.client.create(ctx, groupCreate{
		Key: key, Tenant: plan.Tenant.ValueString(),
		ResourceType: plan.ResourceType.ValueString(),
	})
	if err != nil {
		response.Diagnostics.AddError("Unable to create "+objectType,
			createErrorDetail(plan, err))
		return
	}
	created, err := r.client.read(ctx, plan.ResourceType.ValueString(), key)
	if err != nil {
		// Saving the state with the create's error keeps the group in it as tainted:
		// the next refresh reads its ID by key, and the next apply replaces it.
		plan.Id = types.StringValue("")
		response.Diagnostics.Append(response.State.Set(ctx, plan)...)
		response.Diagnostics.AddError("Unable to read "+objectType,
			common.APIErrorDetail("read", objectType, key, err)+"\n\nPermit created the "+
				"group, but reading its ID failed. Terraform keeps the group as tainted: "+
				"the next apply replaces it, unless you run terraform untaint to keep it.")
		return
	}
	if detail := typeMismatch(created, plan); detail != "" {
		response.Diagnostics.AddAttributeError(path.Root("resource_type"), typeMismatchSummary,
			detail+"\n\nPermit created the group, but the state does not hold it until it "+
				"is imported.")
		return
	}

	plan.Id = types.StringValue(created.ID)
	response.Diagnostics.Append(response.State.Set(ctx, plan)...)
}

// Read refreshes the group, which it reads by its resource type and key. A group
// that is not found is removed from the state.
func (r *GroupResource) Read(ctx context.Context, request resource.ReadRequest,
	response *resource.ReadResponse,
) {
	var state groupModel
	response.Diagnostics.Append(request.State.Get(ctx, &state)...)
	if response.Diagnostics.HasError() {
		return
	}

	key := state.Key.ValueString()
	read, err := r.client.read(ctx, state.ResourceType.ValueString(), key)
	if err != nil {
		if common.IsNotFoundErr(err) {
			response.State.RemoveResource(ctx)
			return
		}
		response.Diagnostics.AddError("Unable to read "+objectType,
			common.APIErrorDetail("read", objectType, key, err))
		return
	}
	if detail := typeMismatch(read, state); detail != "" {
		response.Diagnostics.AddAttributeError(path.Root("resource_type"), typeMismatchSummary,
			detail)
		return
	}
	tenant, err := r.tenantKey(ctx, read.Tenant, state.Tenant.ValueString())
	if err != nil {
		response.Diagnostics.AddError("Unable to read "+objectType,
			common.APIErrorDetail("read", "tenant", read.Tenant, err)+fmt.Sprintf(
				"\n\nThe tenant is the tenant of group %q.", key))
		return
	}

	state.Id = types.StringValue(read.ID)
	state.Key = types.StringValue(read.Key)
	state.Tenant = types.StringValue(tenant)
	response.Diagnostics.Append(response.State.Set(ctx, state)...)
}

// typeMismatchSummary is the summary of the error typeMismatch describes.
const typeMismatchSummary = "Unexpected group resource type"

// typeMismatch returns "" when read, the API's answer to the read of the group in
// model, has model's resource type. Otherwise it returns an error detail that
// names the type the API gave, as when an import ID names the type by its ID
// rather than its key.
func typeMismatch(read groupRead, model groupModel) string {
	want, got := model.ResourceType.ValueString(), read.resourceType()
	if got == want {
		return ""
	}
	key := model.Key.ValueString()
	return fmt.Sprintf("Permit answered the read of group %q of the resource type %q with "+
		"a group of the resource type %q. Name the resource type by its key: import the "+
		"group as %q.", key, want, got, got+":"+key)
}

// tenantKey returns the key of tenant, the group's tenant as the API gives it, by
// key or ID. When tenant is prior, the tenant in the state, it returns it as it
// is. Otherwise it reads the tenant; one that is not found is returned as given.
func (r *GroupResource) tenantKey(ctx context.Context, tenant, prior string) (string, error) {
	if tenant == prior {
		return tenant, nil
	}
	key, err := r.client.tenantKey(ctx, tenant)
	if common.IsNotFoundErr(err) {
		return tenant, nil
	}
	return key, err
}

func (r *GroupResource) Update(_ context.Context, _ resource.UpdateRequest,
	response *resource.UpdateResponse,
) {
	common.AddReplaceOnlyUpdateError(&response.Diagnostics, objectType)
}

func (r *GroupResource) Delete(ctx context.Context, request resource.DeleteRequest,
	response *resource.DeleteResponse,
) {
	var state groupModel
	response.Diagnostics.Append(request.State.Get(ctx, &state)...)
	if response.Diagnostics.HasError() {
		return
	}

	err := r.client.delete(ctx, state.ResourceType.ValueString(), state.Key.ValueString())
	if err != nil && !common.IsNotFoundErr(err) {
		response.Diagnostics.AddError("Unable to delete "+objectType,
			common.APIErrorDetail("delete", objectType, state.Key.ValueString(), err))
		return
	}
}

// ImportState imports a group by its key, as a group of the resource type group,
// or by its resource type's key and its own key.
func (r *GroupResource) ImportState(ctx context.Context,
	request resource.ImportStateRequest, response *resource.ImportStateResponse,
) {
	resourceType, key, typed := strings.Cut(request.ID, ":")
	if !typed {
		resourceType, key = defaultResourceType, request.ID
	}
	if resourceType == "" || key == "" || strings.Contains(key, ":") {
		response.Diagnostics.AddError("Invalid import ID",
			fmt.Sprintf("Expected an import ID in the format %s, got %q. Each part must "+
				"be non-empty and cannot contain \":\".", importFormat, request.ID))
		return
	}
	response.Diagnostics.Append(
		response.State.SetAttribute(ctx, path.Root("resource_type"), resourceType)...)
	response.Diagnostics.Append(response.State.SetAttribute(ctx, path.Root("key"), key)...)
}

// importID returns the import ID of the group in model: its key, preceded by its
// resource type when that is not group.
func importID(model groupModel) string {
	if model.ResourceType.ValueString() == defaultResourceType {
		return model.Key.ValueString()
	}
	return model.ResourceType.ValueString() + ":" + model.Key.ValueString()
}

// createErrorDetail returns the detail of the error err of the create of the group
// in model. A 409 is followed by the import that brings an existing group under
// Terraform; the key may also be that of another resource instance of the type.
func createErrorDetail(model groupModel, err error) string {
	key := model.Key.ValueString()
	detail := common.APIErrorDetail("create", objectType, key, err)
	var statusErr *common.APIStatusError
	if !errors.As(err, &statusErr) || statusErr.StatusCode() != http.StatusConflict {
		return detail
	}
	return detail + fmt.Sprintf("\n\nPermit may already hold a group, or another "+
		"resource instance of the resource type %q, with the key %q. To manage the group "+
		"with Terraform, import it instead of creating it, with an import block or "+
		"with:\n\n  terraform import permitio_group.<name> %q",
		model.ResourceType.ValueString(), key, importID(model))
}
