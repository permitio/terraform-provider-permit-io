// Package environments implements permitio_environment, an environment of a
// Permit.io project.
package environments

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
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

// Ensure the implementation satisfies the expected interfaces.
var (
	_ resource.Resource                = &EnvironmentResource{}
	_ resource.ResourceWithConfigure   = &EnvironmentResource{}
	_ resource.ResourceWithImportState = &EnvironmentResource{}
	_ resource.ResourceWithModifyPlan  = &EnvironmentResource{}
)

// objectType names an environment in diagnostics.
const objectType = "environment"

// importFormat is the format of an environment's import ID.
const importFormat = `"project:environment" or "environment"`

// keyForm is the API's pattern for the key of an environment.
var keyForm = regexp.MustCompile(`^[A-Za-z0-9\-_]+$`)

func NewEnvironmentResource() resource.Resource {
	return &EnvironmentResource{}
}

// EnvironmentResource is permitio_environment.
type EnvironmentResource struct {
	client environmentClient
	// providerProject is the ID of the provider's project, or "" when it has none.
	providerProject string
}

// Configure takes the provider's data, which need not have an environment: an
// environment is managed with a project-level or organization-level API key.
func (r *EnvironmentResource) Configure(ctx context.Context, request resource.ConfigureRequest,
	response *resource.ConfigureResponse,
) {
	data := providerdata.ConfigureWithoutEnvironment(ctx, request, response)
	if data == nil {
		return
	}
	r.client = environmentClient{api: data.API}
	r.providerProject = data.API.ProjectID()
}

func (r *EnvironmentResource) Metadata(_ context.Context, request resource.MetadataRequest,
	response *resource.MetadataResponse,
) {
	response.TypeName = request.ProviderTypeName + "_environment"
}

func (r *EnvironmentResource) Schema(_ context.Context, _ resource.SchemaRequest,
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
		MarkdownDescription: "Manages an environment of a Permit.io project, such as one " +
			"for each stage of a deployment. Permit adds a default tenant, the built-in " +
			"resources and a PDP API key to each environment it creates. Destroying the " +
			"environment, or replacing it, deletes it in Permit with everything in it, such " +
			"as its policy, tenants, users and role assignments. To keep Terraform from " +
			"doing so, set `prevent_destroy` in the resource's `lifecycle` block, as the " +
			"example does. After an environment is deleted, wait an hour before you create " +
			"another with its key in the same project, such as when you destroy a " +
			"configuration and apply it again.\n\n" +
			"Creating an environment needs a project-level or organization-level API key " +
			"of its project. An environment-level key can import, update and delete its " +
			"own environment, but not create one. The environment's settings and JWKS " +
			"are not arguments: Terraform leaves them as they are in Permit. See " +
			"[the documentation](https://api.permit.io/v2/redoc#tag/Environments) for " +
			"more information.",
		Attributes: map[string]schema.Attribute{
			"id": computed("The ID Permit assigns to the environment."),
			"project": schema.StringAttribute{
				MarkdownDescription: "The key or ID of the project the environment is " +
					"in. Defaults to the provider's project: the project of its API key, " +
					"or the one its `project` argument names. With an organization-level " +
					"API key and no `project` in the provider, it is required. Changing " +
					"it to another project replaces the environment; changing it between " +
					"the key and the ID of the same project does not. When its value is " +
					"known only during the apply, such as another resource's attribute, " +
					"Terraform plans an update. If it then names another project, " +
					"Terraform fails the apply with \"Provider produced inconsistent " +
					"final plan\" without changing the environment, and the next plan " +
					"shows the replacement. The same happens when it names a project " +
					"that does not exist at plan, such as one that the same apply " +
					"creates or gives a new key: the plan warns and plans an update. If " +
					"the project still does not exist during the apply, the apply fails " +
					"without changing the environment. When it is left out, a change of the " +
					"provider's project replaces the environment. Must not be empty.",
				Optional:   true,
				Computed:   true,
				Validators: []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"key": schema.StringAttribute{
				MarkdownDescription: "The key that identifies the environment in its " +
					"project, such as `staging`. It holds letters, digits, `-` and `_`. " +
					"Changing it replaces the environment.",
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
				MarkdownDescription: "The name of the environment, such as `Staging`.",
				Required:            true,
			},
			"description": schema.StringAttribute{
				MarkdownDescription: "A description of the environment. Removing it " +
					"clears the description in Permit.",
				Optional: true,
			},
			"custom_branch_name": schema.StringAttribute{
				MarkdownDescription: "The Git branch that holds the environment's policy " +
					"when the project keeps its policy in a Git repository, in place of " +
					"the branch Permit names. Removing it clears it in Permit.",
				Optional: true,
			},
			"organization_id": computed("The ID of the organization the environment is " +
				"in."),
			"project_id": computed("The ID of the project the environment is in."),
			"created_at": computed("When Permit created the environment, as an RFC 3339 " +
				"timestamp."),
			"updated_at": schema.StringAttribute{
				MarkdownDescription: "When Permit last updated the environment, as an RFC " +
					"3339 timestamp.",
				Computed: true,
			},
		},
	}
}

// ModifyPlan plans the project of an environment whose configuration leaves it
// out, and plans to replace the environment when its project changes; see
// planDefaultProject and replaceOnProjectChange. A project that is unknown at plan,
// or does not exist yet, is planned as an update, as it may turn out to be the
// environment's own, and a replacement deletes everything in the environment. When
// it turns out to be another, Terraform plans again during the apply,
// replaceOnProjectChange then plans a replacement, and Terraform fails the apply
// before it changes the environment, because the planned action changed. The next
// plan replaces it.
func (r *EnvironmentResource) ModifyPlan(ctx context.Context, request resource.ModifyPlanRequest,
	response *resource.ModifyPlanResponse,
) {
	if request.Plan.Raw.IsNull() || r.client.api == nil {
		return
	}
	var configured types.String
	response.Diagnostics.Append(request.Config.GetAttribute(ctx, path.Root("project"),
		&configured)...)
	if response.Diagnostics.HasError() {
		return
	}
	switch {
	case configured.IsNull():
		r.planDefaultProject(ctx, request, response)
	case request.State.Raw.IsNull(), configured.IsUnknown():
	default:
		r.replaceOnProjectChange(ctx, request, response, configured.ValueString())
	}
}

// planDefaultProject plans the project of an environment whose configuration
// leaves it out: the provider's project, and a replacement when the environment is
// in another. When the provider has no project either, it fails the create of an
// environment, and keeps an existing one in its project.
func (r *EnvironmentResource) planDefaultProject(ctx context.Context,
	request resource.ModifyPlanRequest, response *resource.ModifyPlanResponse,
) {
	if request.State.Raw.IsNull() {
		if r.providerProject == "" {
			response.Diagnostics.AddAttributeError(path.Root("project"),
				"Missing Permit.io project",
				"The environment needs a project, but its configuration has no project "+
					"and the provider has none: the provider's API key is an "+
					"organization-level key, and neither the provider's project argument "+
					"nor the PERMITIO_PROJECT environment variable is set. Set project in "+
					"the environment or in the provider to the key or ID of the project.")
			return
		}
		response.Diagnostics.Append(response.Plan.SetAttribute(ctx, path.Root("project"),
			r.providerProject)...)
		return
	}
	var prior environmentModel
	response.Diagnostics.Append(request.State.Get(ctx, &prior)...)
	if response.Diagnostics.HasError() {
		return
	}
	inProviderProject := common.SameID(prior.ProjectId.ValueString(), r.providerProject)
	if r.providerProject == "" || inProviderProject {
		response.Diagnostics.Append(response.Plan.SetAttribute(ctx, path.Root("project"),
			prior.Project)...)
		return
	}
	response.Diagnostics.Append(response.Plan.SetAttribute(ctx, path.Root("project"),
		r.providerProject)...)
	response.RequiresReplace = append(response.RequiresReplace, path.Root("project"))
}

// replaceOnProjectChange plans to replace the environment when the configuration
// moves it to the project named configured, as the API cannot move an environment.
// The configuration may name the project by key or by ID, so a change between the
// key and the ID of the environment's own project updates it in place: a
// replacement would delete everything in the environment. A project that does not
// exist is planned as an update with a warning, as the apply may create it, and a
// replacement for a misspelt key would delete the environment; Update then fails
// if the project still does not exist. See inOwnProject.
func (r *EnvironmentResource) replaceOnProjectChange(ctx context.Context,
	request resource.ModifyPlanRequest, response *resource.ModifyPlanResponse,
	configured string,
) {
	var prior environmentModel
	response.Diagnostics.Append(request.State.Get(ctx, &prior)...)
	if response.Diagnostics.HasError() || configured == prior.Project.ValueString() ||
		common.SameID(configured, prior.ProjectId.ValueString()) {
		return
	}
	own, missing := r.inOwnProject(ctx, configured, prior, &response.Diagnostics)
	switch {
	case own || response.Diagnostics.HasError():
	case missing != nil:
		response.Diagnostics.AddAttributeWarning(path.Root("project"),
			"Permit.io project not found",
			common.APIErrorDetail("read", "project", configured, missing)+fmt.Sprintf("\n\n"+
				"Terraform plans to update the environment %q in its project, %s. If this "+
				"apply creates the project, Terraform fails the apply with \"Provider "+
				"produced inconsistent final plan\" once the project exists, without "+
				"changing the environment, and the next plan replaces it. Otherwise the "+
				"apply fails without changing the environment: set project to the key or ID "+
				"of an existing project.", prior.Key.ValueString(),
				prior.ProjectId.ValueString()))
	default:
		response.RequiresReplace = append(response.RequiresReplace, path.Root("project"))
	}
}

// inOwnProject reports whether project names the project of the environment prior.
// It reads the environment by its ID in project: the API finds it only in its own
// project, and answers 404 in another. On that 404 it reads the project, and
// returns the error of that read as missing when the project does not exist, such
// as one that the apply creates or a misspelt key: that is not another project.
// Any other failed read adds an error on project to diags, rather than risk a
// replacement.
func (r *EnvironmentResource) inOwnProject(ctx context.Context, project string,
	prior environmentModel, diags *diag.Diagnostics,
) (own bool, missing error) {
	_, err := r.client.read(ctx, project, prior.Id.ValueString())
	if err == nil {
		return true, nil
	}
	if !common.IsNotFoundErr(err) {
		diags.AddAttributeError(path.Root("project"), "Unable to read "+objectType,
			common.APIErrorDetail("read", objectType, prior.Key.ValueString(), err)+
				fmt.Sprintf("\n\nThe provider reads the environment in the project %q to "+
					"tell whether project names the environment's own project, %s, or "+
					"another one, which replaces the environment.", project,
					prior.ProjectId.ValueString()))
		return false, nil
	}
	err = r.client.readProject(ctx, project)
	switch {
	case common.IsNotFoundErr(err):
		return false, err
	case err != nil:
		diags.AddAttributeError(path.Root("project"), "Unable to read project",
			common.APIErrorDetail("read", "project", project, err)+fmt.Sprintf("\n\n"+
				"The provider reads the project to tell whether it exists before it "+
				"moves the environment %q out of its project, %s.", prior.Key.ValueString(),
				prior.ProjectId.ValueString()))
	}
	return false, nil
}

// staysInProject reports whether the update of the environment state, whose plan
// names project, leaves it in its own project. A plan that names another project
// is one whose project did not exist at plan; if it still does not, or the
// environment is not in it, staysInProject adds an error on project to diags, so
// that Update changes nothing.
func (r *EnvironmentResource) staysInProject(ctx context.Context, project string,
	state environmentModel, diags *diag.Diagnostics,
) bool {
	if project == state.Project.ValueString() ||
		common.SameID(project, state.ProjectId.ValueString()) {
		return true
	}
	own, missing := r.inOwnProject(ctx, project, state, diags)
	switch {
	case own:
		return true
	case missing != nil:
		diags.AddAttributeError(path.Root("project"), "Permit.io project not found",
			common.APIErrorDetail("read", "project", project, missing)+fmt.Sprintf("\n\n"+
				"Set project to the key or ID of an existing project. The environment %q "+
				"stays in its project, %s.", state.Key.ValueString(),
				state.ProjectId.ValueString()))
	case !diags.HasError():
		diags.AddAttributeError(path.Root("project"), "Unable to update "+objectType,
			fmt.Sprintf("The environment %q is not in the project %q, and the API cannot "+
				"move an environment. Run terraform apply again: its plan replaces the "+
				"environment, or creates it if it no longer exists.", state.Key.ValueString(),
				project))
	}
	return false
}

func (r *EnvironmentResource) Create(ctx context.Context, request resource.CreateRequest,
	response *resource.CreateResponse,
) {
	var plan environmentModel
	response.Diagnostics.Append(request.Plan.Get(ctx, &plan)...)
	if response.Diagnostics.HasError() {
		return
	}

	created, err := r.client.create(ctx, plan.Project.ValueString(), environmentCreate{
		Key:              plan.Key.ValueString(),
		Name:             plan.Name.ValueString(),
		Description:      plan.Description.ValueStringPointer(),
		CustomBranchName: plan.CustomBranchName.ValueStringPointer(),
	})
	if err != nil {
		response.Diagnostics.AddError("Unable to create "+objectType,
			createErrorDetail(plan.Project.ValueString(), plan.Key.ValueString(), err))
		return
	}

	response.Diagnostics.Append(response.State.Set(ctx, created.toModel(plan.Project))...)
}

// Read refreshes the environment, which it reads by its project and key. An
// environment that is not found is removed from the state.
func (r *EnvironmentResource) Read(ctx context.Context, request resource.ReadRequest,
	response *resource.ReadResponse,
) {
	var state environmentModel
	response.Diagnostics.Append(request.State.Get(ctx, &state)...)
	if response.Diagnostics.HasError() {
		return
	}

	read, err := r.client.read(ctx, state.projectRef(), state.Key.ValueString())
	if err != nil {
		if common.IsNotFoundErr(err) {
			response.State.RemoveResource(ctx)
			return
		}
		response.Diagnostics.AddError("Unable to read "+objectType,
			common.APIErrorDetail("read", objectType, state.Key.ValueString(), err))
		return
	}

	response.Diagnostics.Append(response.State.Set(ctx, read.toModel(state.Project))...)
}

func (r *EnvironmentResource) Update(ctx context.Context, request resource.UpdateRequest,
	response *resource.UpdateResponse,
) {
	var plan, state environmentModel
	response.Diagnostics.Append(request.Plan.Get(ctx, &plan)...)
	response.Diagnostics.Append(request.State.Get(ctx, &state)...)
	if response.Diagnostics.HasError() ||
		!r.staysInProject(ctx, plan.Project.ValueString(), state, &response.Diagnostics) {
		return
	}

	updated, err := r.client.update(ctx, state.projectRef(), state.Id.ValueString(),
		environmentUpdate{
			Name:             plan.Name.ValueString(),
			Description:      plan.Description.ValueStringPointer(),
			CustomBranchName: plan.CustomBranchName.ValueStringPointer(),
		})
	if err != nil {
		response.Diagnostics.AddError("Unable to update "+objectType,
			common.APIErrorDetail("update", objectType, plan.Key.ValueString(), err))
		return
	}

	response.Diagnostics.Append(response.State.Set(ctx, updated.toModel(plan.Project))...)
}

// Delete deletes the environment with everything in it. An environment that is
// already gone counts as deleted.
//
// Update and Delete name the environment by ID: the API resolves an environment
// that a path names by key through a cache that a delete does not clear, so for an
// hour after an environment is deleted, an update or a delete by its key of a new
// environment with the same key answers 404.
func (r *EnvironmentResource) Delete(ctx context.Context, request resource.DeleteRequest,
	response *resource.DeleteResponse,
) {
	var state environmentModel
	response.Diagnostics.Append(request.State.Get(ctx, &state)...)
	if response.Diagnostics.HasError() {
		return
	}

	err := r.client.delete(ctx, state.projectRef(), state.Id.ValueString())
	if err != nil && !common.IsNotFoundErr(err) {
		response.Diagnostics.AddError("Unable to delete "+objectType,
			common.APIErrorDetail("delete", objectType, state.Key.ValueString(), err))
		return
	}
}

// ImportState imports an environment by its project and its key or ID, or by its
// key or ID alone, in the provider's project.
func (r *EnvironmentResource) ImportState(ctx context.Context,
	request resource.ImportStateRequest, response *resource.ImportStateResponse,
) {
	project, environment, qualified := strings.Cut(request.ID, ":")
	if !qualified {
		project, environment = r.providerProject, request.ID
	}
	if (qualified && project == "") || environment == "" || strings.Contains(environment, ":") {
		response.Diagnostics.AddError("Invalid import ID",
			fmt.Sprintf("Expected an import ID in the format %s, got %q. Each part must "+
				"be non-empty and cannot contain \":\".", importFormat, request.ID))
		return
	}
	if project == "" {
		response.Diagnostics.AddError("Missing Permit.io project",
			fmt.Sprintf("The import ID %q names no project, and the provider has none: "+
				"its API key is an organization-level key, and neither its project "+
				"argument nor the PERMITIO_PROJECT environment variable is set. Import "+
				"the environment as \"project:%s\".", request.ID, request.ID))
		return
	}
	response.Diagnostics.Append(
		response.State.SetAttribute(ctx, path.Root("project"), project)...)
	response.Diagnostics.Append(
		response.State.SetAttribute(ctx, path.Root("key"), environment)...)
}

// createErrorDetail returns the detail of the error of a failed create of the
// environment with key key in project. On a conflict it says how to import an
// environment that exists, and to wait when one with the key was deleted within
// the hour; when the API refuses the API key, it says which keys can create one.
func createErrorDetail(project, key string, err error) string {
	detail := common.APIErrorDetail("create", objectType, key, err)
	var statusErr *common.APIStatusError
	if !errors.As(err, &statusErr) {
		return detail
	}
	switch statusErr.StatusCode() {
	case http.StatusConflict:
		return detail + fmt.Sprintf("\n\nThe project %q may already have an environment "+
			"with the key %q. To manage it with Terraform, import it instead of creating "+
			"it, with an import block or with:\n\n  terraform import "+
			"permitio_environment.<name> %q\n\nOr an environment with this key was "+
			"deleted within the last hour, such as by a destroy of this configuration: "+
			"the API keeps a deleted environment's key for an hour, so wait before you "+
			"create it again.", project, key, project+":"+key)
	case http.StatusUnauthorized, http.StatusForbidden:
		return detail + "\n\nCreating an environment needs a project-level or " +
			"organization-level API key of its project. An environment-level key " +
			"cannot create one."
	}
	return detail
}
