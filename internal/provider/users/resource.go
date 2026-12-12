package users

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework-jsontypes/jsontypes"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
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
	_ resource.Resource                = &UserResource{}
	_ resource.ResourceWithConfigure   = &UserResource{}
	_ resource.ResourceWithImportState = &UserResource{}
)

// objectType names a user in diagnostics.
const objectType = "user"

// keyForm is the API's pattern for the key of a user.
var keyForm = regexp.MustCompile(`^[A-Za-z0-9|@+\-._]+$`)

func NewUserResource() resource.Resource {
	return &UserResource{}
}

// UserResource is permitio_user.
type UserResource struct {
	client userResourceClient
}

func (r *UserResource) Configure(ctx context.Context, request resource.ConfigureRequest,
	response *resource.ConfigureResponse,
) {
	data := providerdata.Configure(ctx, request, response)
	if data == nil {
		return
	}
	r.client = userResourceClient{api: data.API}
}

func (r *UserResource) Metadata(_ context.Context, request resource.MetadataRequest,
	response *resource.MetadataResponse,
) {
	response.TypeName = request.ProviderTypeName + "_user"
}

func (r *UserResource) Schema(_ context.Context, _ resource.SchemaRequest,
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
		MarkdownDescription: "Manages a user in the Permit.io environment, such as a " +
			"service account or a test user. Roles are not an argument of the user: " +
			"assign them with `permitio_role_assignment` or " +
			"`permitio_resource_instance_role_assignment`, and set their `user` from " +
			"the user's `key` attribute, so that Terraform creates the user before its " +
			"assignments. Destroying the user also removes its role assignments and " +
			"its membership in every tenant. When an application also syncs the user, " +
			"such as with an SDK's `sync_user`, its changes are changes made outside " +
			"Terraform: the next apply sets the user back to the configuration. " +
			"Creating a user whose key already exists in Permit fails; import the user " +
			"instead. See [the documentation](https://api.permit.io/v2/redoc#tag/" +
			"Users) for more information.",
		Attributes: map[string]schema.Attribute{
			"id":              computedID("The ID Permit assigns to the user."),
			"organization_id": computedID("The ID of the organization the user is in."),
			"project_id":      computedID("The ID of the project the user is in."),
			"environment_id":  computedID("The ID of the environment the user is in."),
			"key": schema.StringAttribute{
				MarkdownDescription: "The key that identifies the user, such as an " +
					"email address or the ID your identity provider gives the user. It " +
					"holds letters, digits, `|`, `@`, `+`, `-`, `.` and `_`, and is not " +
					"`.` or `..`. Changing it replaces the user, which removes its role " +
					"assignments.",
				Required: true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
				Validators: []validator.String{
					stringvalidator.RegexMatches(keyForm, "must hold only letters, digits, "+
						"|, @, +, -, . and _"),
					stringvalidator.NoneOf(".", ".."),
				},
			},
			"email": schema.StringAttribute{
				MarkdownDescription: "The user's email address, such as " +
					"`jane@example.com`. Write it as Permit stores it: the bare address, " +
					"without a display name or spaces around it, with the domain in " +
					"lowercase and in Unicode rather than its `xn--` form. The provider " +
					"checks the form of the address only: Permit can still reject an " +
					"address at apply, such as one with two dots in a row. Removing it " +
					"clears the email in Permit.",
				Optional:   true,
				Validators: []validator.String{emailValidator{}},
			},
			"first_name": schema.StringAttribute{
				MarkdownDescription: "The user's first name. Removing it clears the first " +
					"name in Permit.",
				Optional: true,
			},
			"last_name": schema.StringAttribute{
				MarkdownDescription: "The user's last name. Removing it clears the last " +
					"name in Permit.",
				Optional: true,
			},
			"attributes": schema.StringAttribute{
				MarkdownDescription: "Arbitrary attributes of the user in JSON format, " +
					"which ABAC rules and user sets can match on. A JSON object, such as " +
					"`jsonencode({ department = \"finance\" })`. Differences in " +
					"whitespace and key order from the object Permit returns do not show " +
					"as changes. An apply replaces the user's attributes in Permit with " +
					"this object; removing it clears them.",
				Optional:   true,
				CustomType: jsontypes.NormalizedType{},
				Validators: []validator.String{common.JSONObject(
					"Invalid user attributes",
					"attributes must be a JSON object, such as jsonencode({ department = "+
						"\"finance\" }) returns, not %s. Leave the argument out for a user "+
						"without attributes.")},
			},
		},
	}
}

func (r *UserResource) Create(ctx context.Context, request resource.CreateRequest,
	response *resource.CreateResponse,
) {
	var plan userResourceModel
	response.Diagnostics.Append(request.Plan.Get(ctx, &plan)...)
	if response.Diagnostics.HasError() {
		return
	}

	created, err := r.client.create(ctx, plan)
	if err != nil {
		response.Diagnostics.AddError("Unable to create "+objectType,
			createErrorDetail(plan.Key.ValueString(), err))
		return
	}

	response.Diagnostics.Append(response.State.Set(ctx, created)...)
}

func (r *UserResource) Read(ctx context.Context, request resource.ReadRequest,
	response *resource.ReadResponse,
) {
	var state userResourceModel
	response.Diagnostics.Append(request.State.Get(ctx, &state)...)
	if response.Diagnostics.HasError() {
		return
	}

	read, err := r.client.read(ctx, state.Key.ValueString(), state.Attributes)
	if err != nil {
		if common.IsNotFoundErr(err) {
			response.State.RemoveResource(ctx)
			return
		}
		response.Diagnostics.AddError("Unable to read "+objectType,
			common.APIErrorDetail("read", objectType, state.Key.ValueString(), err))
		return
	}

	response.Diagnostics.Append(response.State.Set(ctx, read)...)
}

func (r *UserResource) Update(ctx context.Context, request resource.UpdateRequest,
	response *resource.UpdateResponse,
) {
	var plan userResourceModel
	response.Diagnostics.Append(request.Plan.Get(ctx, &plan)...)
	if response.Diagnostics.HasError() {
		return
	}

	updated, err := r.client.update(ctx, plan)
	if err != nil {
		response.Diagnostics.AddError("Unable to update "+objectType,
			common.APIErrorDetail("update", objectType, plan.Key.ValueString(), err))
		return
	}

	response.Diagnostics.Append(response.State.Set(ctx, updated)...)
}

func (r *UserResource) Delete(ctx context.Context, request resource.DeleteRequest,
	response *resource.DeleteResponse,
) {
	var state userResourceModel
	response.Diagnostics.Append(request.State.Get(ctx, &state)...)
	if response.Diagnostics.HasError() {
		return
	}

	err := r.client.delete(ctx, state.Key.ValueString())
	if err != nil && !common.IsNotFoundErr(err) {
		response.Diagnostics.AddError("Unable to delete "+objectType,
			common.APIErrorDetail("delete", objectType, state.Key.ValueString(), err))
		return
	}
}

// ImportState imports a user by its key.
func (r *UserResource) ImportState(ctx context.Context,
	request resource.ImportStateRequest, response *resource.ImportStateResponse,
) {
	common.ImportState(ctx, "key", request, response)
}

// createErrorDetail returns the detail of the error of a failed create of the user
// with key key. When the API answers that the user exists, it is followed by the
// import that brings the user under Terraform: the provider does not take over an
// existing user on create.
func createErrorDetail(key string, err error) string {
	detail := common.APIErrorDetail("create", objectType, key, err)
	var statusErr *common.APIStatusError
	if !errors.As(err, &statusErr) || statusErr.StatusCode() != http.StatusConflict {
		return detail
	}
	return detail + fmt.Sprintf("\n\nA user with the key %q already exists in Permit. "+
		"To manage it with Terraform, import it instead of creating it, with an import "+
		"block or with:\n\n  terraform import permitio_user.<name> %q", key, key)
}
