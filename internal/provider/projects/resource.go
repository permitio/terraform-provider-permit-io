// Package projects implements permitio_project, a project of a Permit.io
// organization.
package projects

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"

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
	_ resource.Resource                = &ProjectResource{}
	_ resource.ResourceWithConfigure   = &ProjectResource{}
	_ resource.ResourceWithImportState = &ProjectResource{}
)

// objectType names a project in diagnostics.
const objectType = "project"

// keyForm is the API's pattern for the key of a project.
var keyForm = regexp.MustCompile(`^[A-Za-z0-9\-_]+$`)

// urnNamespaceForm is the API's pattern for the URN namespace of a project. The
// API matches it at the start of the value only, and so does the validator.
var urnNamespaceForm = regexp.MustCompile(`^[a-z0-9-]{2,}`)

func NewProjectResource() resource.Resource {
	return &ProjectResource{}
}

// ProjectResource is permitio_project.
type ProjectResource struct {
	client projectClient
}

// Configure takes the provider's data, which need not have an environment: a
// project is managed with an organization-level or project-level API key.
func (r *ProjectResource) Configure(ctx context.Context, request resource.ConfigureRequest,
	response *resource.ConfigureResponse,
) {
	data := providerdata.ConfigureWithoutEnvironment(ctx, request, response)
	if data == nil {
		return
	}
	r.client = projectClient{api: data.API}
}

func (r *ProjectResource) Metadata(_ context.Context, request resource.MetadataRequest,
	response *resource.MetadataResponse,
) {
	response.TypeName = request.ProviderTypeName + "_project"
}

func (r *ProjectResource) Schema(_ context.Context, _ resource.SchemaRequest,
	response *resource.SchemaResponse,
) {
	computed := func(description string) schema.StringAttribute {
		return schema.StringAttribute{
			MarkdownDescription: description,
			Computed:            true,
			PlanModifiers: []planmodifier.String{
				stringplanmodifier.UseNonNullStateForUnknown(),
			},
		}
	}
	response.Schema = schema.Schema{
		MarkdownDescription: "Manages a project of a Permit.io organization. The provider " +
			"creates the project without environments: add each environment with a " +
			"`permitio_environment` whose `project` is the project's key or ID, as the " +
			"example does. Destroying the project, or replacing it, deletes it in Permit " +
			"with every environment in it and everything in those environments, such as " +
			"their policy, tenants, users and role assignments. To keep Terraform from " +
			"doing so, set `prevent_destroy` in the resource's `lifecycle` block, as the " +
			"example does. Terraform does not see that a replacement deleted the " +
			"project's environments until it refreshes them: the next plan creates each " +
			"`permitio_environment` that names the project by key again, empty. One that " +
			"names it by ID fails the apply that replaces the project with \"Provider " +
			"produced inconsistent final plan\", as does one that names it by a key the " +
			"apply changes, and the next apply creates it again. To replace an " +
			"environment in the same apply as its project, add " +
			"`replace_triggered_by = [permitio_project.<name>.id]` to the `lifecycle` " +
			"block of the `permitio_environment`.\n\n" +
			"Creating a project needs an organization-level API key. A project-level key " +
			"of the project can import, update and delete it, but not create one. The " +
			"project's settings and active policy repository are not arguments: " +
			"Terraform leaves them as they are in Permit. See " +
			"[the documentation](https://api.permit.io/v2/redoc#tag/Projects) for more " +
			"information.",
		Attributes: map[string]schema.Attribute{
			"id": computed("The ID Permit assigns to the project."),
			"key": schema.StringAttribute{
				MarkdownDescription: "The key that identifies the project in its " +
					"organization, such as `billing`. It holds letters, digits, `-` and " +
					"`_`. Changing it replaces the project.",
				Required: true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
				Validators: []validator.String{
					stringvalidator.RegexMatches(keyForm, "must hold only letters, digits, "+
						"- and _"),
				},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "The name of the project, such as `Billing`.",
				Required:            true,
			},
			"description": schema.StringAttribute{
				MarkdownDescription: "A description of the project. Removing it clears " +
					"the description in Permit.",
				Optional: true,
			},
			"urn_namespace": schema.StringAttribute{
				MarkdownDescription: "The namespace of the URNs of the project's objects. " +
					"It starts with at least two lower-case letters, digits or `-`, such " +
					"as `billing-eu`. Without it, Permit makes the URNs from the " +
					"project's key. Permit cannot change it, so changing it to another " +
					"value replaces the project. Removing it from the configuration " +
					"keeps the namespace the project has.",
				Optional: true,
				Computed: true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
					stringplanmodifier.RequiresReplace(),
				},
				Validators: []validator.String{
					stringvalidator.RegexMatches(urnNamespaceForm, "must start with at "+
						"least two lower-case letters, digits or -"),
				},
			},
			"organization_id": computed("The ID of the organization the project is in."),
			"created_at": computed("When Permit created the project, as an RFC 3339 " +
				"timestamp."),
			"updated_at": schema.StringAttribute{
				MarkdownDescription: "When Permit last updated the project, as an RFC " +
					"3339 timestamp.",
				Computed: true,
			},
		},
	}
}

func (r *ProjectResource) Create(ctx context.Context, request resource.CreateRequest,
	response *resource.CreateResponse,
) {
	var plan projectModel
	response.Diagnostics.Append(request.Plan.Get(ctx, &plan)...)
	if response.Diagnostics.HasError() {
		return
	}

	body := projectCreate{
		Key:         plan.Key.ValueString(),
		Name:        plan.Name.ValueString(),
		Description: plan.Description.ValueStringPointer(),
	}
	// A URN namespace that the configuration leaves out is unknown until the API
	// answers, and is left out of the body.
	if !plan.UrnNamespace.IsUnknown() {
		body.UrnNamespace = plan.UrnNamespace.ValueStringPointer()
	}
	created, err := r.client.create(ctx, body)
	if err != nil {
		response.Diagnostics.AddError("Unable to create "+objectType,
			createErrorDetail(plan.Key.ValueString(), err))
		return
	}

	response.Diagnostics.Append(response.State.Set(ctx, created.toModel())...)
}

// Read refreshes the project, which it reads by its key. A project that is not
// found is removed from the state.
func (r *ProjectResource) Read(ctx context.Context, request resource.ReadRequest,
	response *resource.ReadResponse,
) {
	var state projectModel
	response.Diagnostics.Append(request.State.Get(ctx, &state)...)
	if response.Diagnostics.HasError() {
		return
	}

	read, err := r.client.read(ctx, state.Key.ValueString())
	if err != nil {
		if common.IsNotFoundErr(err) {
			response.State.RemoveResource(ctx)
			return
		}
		response.Diagnostics.AddError("Unable to read "+objectType,
			common.APIErrorDetail("read", objectType, state.Key.ValueString(), err))
		return
	}

	response.Diagnostics.Append(response.State.Set(ctx, read.toModel())...)
}

func (r *ProjectResource) Update(ctx context.Context, request resource.UpdateRequest,
	response *resource.UpdateResponse,
) {
	var plan, state projectModel
	response.Diagnostics.Append(request.Plan.Get(ctx, &plan)...)
	response.Diagnostics.Append(request.State.Get(ctx, &state)...)
	if response.Diagnostics.HasError() {
		return
	}

	updated, err := r.client.update(ctx, state.Key.ValueString(), projectUpdate{
		Name:        plan.Name.ValueString(),
		Description: plan.Description.ValueStringPointer(),
	})
	if err != nil {
		response.Diagnostics.AddError("Unable to update "+objectType,
			common.APIErrorDetail("update", objectType, plan.Key.ValueString(), err))
		return
	}

	response.Diagnostics.Append(response.State.Set(ctx, updated.toModel())...)
}

// Delete deletes the project with every environment in it. A project that is
// already gone counts as deleted.
func (r *ProjectResource) Delete(ctx context.Context, request resource.DeleteRequest,
	response *resource.DeleteResponse,
) {
	var state projectModel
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

// ImportState imports a project by its key or ID, which Read replaces with the
// project's key.
func (r *ProjectResource) ImportState(ctx context.Context,
	request resource.ImportStateRequest, response *resource.ImportStateResponse,
) {
	common.ImportState(ctx, "key", request, response)
}

// createErrorDetail returns the detail of the error of a failed create of the
// project with key key. On a conflict it says how to import a project that
// exists; when the API refuses the API key, it says which key can create one.
func createErrorDetail(key string, err error) string {
	detail := common.APIErrorDetail("create", objectType, key, err)
	var statusErr *common.APIStatusError
	if !errors.As(err, &statusErr) {
		return detail
	}
	switch statusErr.StatusCode() {
	case http.StatusConflict:
		return detail + fmt.Sprintf("\n\nThe organization may already have a project with "+
			"the key %q. To manage it with Terraform, import it instead of creating it, "+
			"with an import block or with:\n\n  terraform import permitio_project.<name> "+
			"%q", key, key)
	case http.StatusUnauthorized, http.StatusForbidden:
		return detail + "\n\nCreating a project needs an organization-level API key. A " +
			"project-level or environment-level key cannot create one."
	}
	return detail
}
