// Package policy_repos implements permitio_policy_repo, a Git repository that
// holds the policy of a Permit.io project.
package policy_repos

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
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
	_ resource.Resource                = &PolicyRepoResource{}
	_ resource.ResourceWithConfigure   = &PolicyRepoResource{}
	_ resource.ResourceWithImportState = &PolicyRepoResource{}
	_ resource.ResourceWithModifyPlan  = &PolicyRepoResource{}
)

// objectType names a policy repository in diagnostics.
const objectType = "policy repository"

// keyForm is the API's pattern for the key of a policy repository.
var keyForm = regexp.MustCompile(`^[A-Za-z0-9\-_]+$`)

// reservedKeys are the keys that name the routes of a project's active repository
// in the place of a repository's key: GET .../repos/active and PUT
// .../repos/disable. The API rejects them in any case.
var reservedKeys = []string{"active", "disable"}

// urlForm is the API's pattern for the URL of a policy repository: an SSH URL
// in the form git@host:path, or ssh://user@host[:port]/path.
var urlForm = regexp.MustCompile(`^(?:git@[A-Za-z0-9.-]+:[A-Za-z0-9_.@/-]+|` +
	`ssh://[A-Za-z0-9_.@-]+@[A-Za-z0-9.-]+(?::[0-9]+)?(?:/[A-Za-z0-9_.@-]+)+)$`)

func NewPolicyRepoResource() resource.Resource {
	return &PolicyRepoResource{}
}

// PolicyRepoResource is permitio_policy_repo.
type PolicyRepoResource struct {
	client policyRepoClient
	// providerProject is the ID of the provider's project, or "" when it has none.
	providerProject string
}

// Configure takes the provider's data, which need not have an environment: a
// policy repository is managed with a project-level or organization-level API key.
func (r *PolicyRepoResource) Configure(ctx context.Context, request resource.ConfigureRequest,
	response *resource.ConfigureResponse,
) {
	data := providerdata.ConfigureWithoutEnvironment(ctx, request, response)
	if data == nil {
		return
	}
	r.client = policyRepoClient{api: data.API}
	r.providerProject = data.API.ProjectID()
}

func (r *PolicyRepoResource) Metadata(_ context.Context, request resource.MetadataRequest,
	response *resource.MetadataResponse,
) {
	response.TypeName = request.ProviderTypeName + "_policy_repo"
}

func (r *PolicyRepoResource) Schema(_ context.Context, _ resource.SchemaRequest,
	response *resource.SchemaResponse,
) {
	replaced := func(description string, optional bool) schema.StringAttribute {
		return schema.StringAttribute{
			MarkdownDescription: description,
			Required:            !optional,
			Optional:            optional,
			PlanModifiers: []planmodifier.String{
				stringplanmodifier.RequiresReplace(),
			},
			Validators: []validator.String{stringvalidator.LengthAtLeast(1)},
		}
	}
	url := replaced("The SSH URL of the Git repository, in the form "+
		"`git@github.com:acme/policies.git` or "+
		"`ssh://git@git.example.com:2222/acme/policies.git`. The API does not take an "+
		"HTTPS URL. Changing it replaces the repository.", false)
	url.Validators = append(url.Validators, stringvalidator.RegexMatches(urlForm,
		"must be an SSH URL, such as git@github.com:acme/policies.git or "+
			"ssh://git@git.example.com:2222/acme/policies.git"))
	mainBranch := replaced("The branch of the repository that Permit reads the policy "+
		"from. Defaults to `main`. Changing it replaces the repository.", true)
	mainBranch.Computed = true
	mainBranch.Default = stringdefault.StaticString("main")

	response.Schema = schema.Schema{
		MarkdownDescription: "Manages a Git repository that holds the policy of a " +
			"Permit.io project, for Permit's GitOps flow. Permit checks a new repository " +
			"some time after it is created, which `status` shows, and, with " +
			"`activate_when_validated`, makes a valid one the project's active policy " +
			"repository, which `active` shows. The provider does not wait for either: " +
			"`status` and `active` change on a later refresh. It does not activate or " +
			"disable a repository itself.\n\n" +
			"The API cannot change a repository, so changing any argument but `project` " +
			"replaces it. Destroying the repository, or replacing it, deletes it in " +
			"Permit, also when it is the project's active repository.\n\n" +
			"Managing a policy repository needs a project-level or organization-level " +
			"API key of its project. See [the documentation]" +
			"(https://api.permit.io/v2/redoc#tag/Policy-Git-Repositories) for more " +
			"information.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "The ID Permit assigns to the repository.",
				Computed:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseNonNullStateForUnknown(),
				},
			},
			"project": schema.StringAttribute{
				MarkdownDescription: "The key or ID of the project the repository is " +
					"in. Defaults to the provider's project: the project of its API key, " +
					"or the one its `project` argument names. With an organization-level " +
					"API key and no `project` in the provider, it is required. Changing " +
					"it to another project replaces the repository; changing it between " +
					"the key and the ID of the same project does not. When its value is " +
					"known only during the apply, such as another resource's attribute, " +
					"Terraform plans an update. If it then names another project, " +
					"Terraform fails the apply with \"Provider produced inconsistent " +
					"final plan\" without changing the repository, and the next plan " +
					"shows the replacement. The same happens when it names a project " +
					"that the same apply creates, such as by its key. When it names a " +
					"project that does not exist, the plan warns and the apply fails " +
					"without changing the repository. When it is left out, a change of the " +
					"provider's project replaces the repository. Must not be empty.",
				Optional:   true,
				Computed:   true,
				Validators: []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"key": schema.StringAttribute{
				MarkdownDescription: "The key that identifies the repository in its " +
					"project, such as `policies`. It holds letters, digits, `-` and `_`, " +
					"and cannot be `active` or `disable`, in any case, which name the " +
					"API's routes for the project's active repository. Changing it " +
					"replaces the repository.",
				Required: true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
				Validators: []validator.String{
					stringvalidator.RegexMatches(keyForm, "must hold only letters, digits, "+
						"- and _"),
					stringvalidator.NoneOfCaseInsensitive(reservedKeys...),
				},
			},
			"url":              url,
			"main_branch_name": mainBranch,
			"activate_when_validated": schema.BoolAttribute{
				MarkdownDescription: "Whether Permit makes the repository the " +
					"project's active policy repository once it finds the repository " +
					"valid. Defaults to `false`. Changing it replaces the repository.",
				Optional: true,
				Computed: true,
				Default:  booldefault.StaticBool(false),
				PlanModifiers: []planmodifier.Bool{
					boolplanmodifier.RequiresReplace(),
				},
			},
			"credentials": schema.SingleNestedAttribute{
				MarkdownDescription: "The SSH credentials with which Permit reaches the " +
					"repository, such as those of a deploy key of the repository. " +
					"Changing any of them replaces the repository.",
				Required: true,
				Attributes: map[string]schema.Attribute{
					"username": replaced("The SSH user name, such as `git`.", false),
					"private_key": schema.StringAttribute{
						MarkdownDescription: "The SSH private key. It is sensitive: " +
							"Terraform hides it in plan output, but still stores it in " +
							"plain text in the state. Take it from a variable marked " +
							"`sensitive = true` rather than writing it in the " +
							"configuration. The API never returns it, so the provider " +
							"keeps the one the state has: Terraform does not detect a key " +
							"changed outside Terraform, and an import leaves it out of the " +
							"state until the next apply, which sets it without replacing " +
							"the repository.",
						Required:  true,
						Sensitive: true,
						PlanModifiers: []planmodifier.String{
							stringplanmodifier.RequiresReplaceIf(replaceKnownPrivateKey,
								"Changing the private key replaces the repository, unless "+
									"the state has none, as after an import.",
								"Changing the private key replaces the repository, unless "+
									"the state has none, as after an import."),
						},
						Validators: []validator.String{stringvalidator.LengthAtLeast(1)},
					},
					"public_key": replaced("The SSH public key of `private_key`.", true),
				},
			},
			"status": schema.StringAttribute{
				MarkdownDescription: "Whether Permit can use the repository: `pending` " +
					"until Permit checks it, then `valid` or `invalid`. It changes on a " +
					"refresh after the apply.",
				Computed: true,
			},
			"active": schema.BoolAttribute{
				MarkdownDescription: "Whether the repository is the project's active " +
					"policy repository. It changes on a refresh after the apply.",
				Computed: true,
			},
		},
	}
}

// replaceKnownPrivateKey replaces the repository when its private key changes,
// unless the state has none: the state of an imported repository has no private
// key, which the API does not return, and the next apply puts the configuration's
// key in the state.
func replaceKnownPrivateKey(_ context.Context, request planmodifier.StringRequest,
	response *stringplanmodifier.RequiresReplaceIfFuncResponse,
) {
	response.RequiresReplace = !request.StateValue.IsNull()
}

// ModifyPlan plans the project of a repository whose configuration leaves it out,
// and plans to replace the repository when its project changes; see
// planDefaultProject and replaceOnProjectChange. A project that is unknown at plan
// is planned as an update, as it may turn out to be the repository's own, and so
// is one that is not found, as the apply may create it; see sameProject. When it
// turns out to be another, Terraform plans again during the apply,
// replaceOnProjectChange then plans a replacement, and Terraform fails the apply
// before it changes the repository, because the planned action changed. The next
// plan replaces it.
func (r *PolicyRepoResource) ModifyPlan(ctx context.Context, request resource.ModifyPlanRequest,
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

// planDefaultProject plans the project of a repository whose configuration leaves
// it out: the provider's project, and a replacement when the repository is in
// another. When the provider has no project either, it fails the create of a
// repository, and keeps an existing one in its project.
func (r *PolicyRepoResource) planDefaultProject(ctx context.Context,
	request resource.ModifyPlanRequest, response *resource.ModifyPlanResponse,
) {
	if request.State.Raw.IsNull() {
		if r.providerProject == "" {
			response.Diagnostics.AddAttributeError(path.Root("project"),
				"Missing Permit.io project",
				"The policy repository needs a project, but its configuration has no "+
					"project and the provider has none: the provider's API key is an "+
					"organization-level key, and neither the provider's project argument "+
					"nor the PERMITIO_PROJECT environment variable is set. Set project in "+
					"the policy repository or in the provider to the key or ID of the "+
					"project.")
			return
		}
		response.Diagnostics.Append(response.Plan.SetAttribute(ctx, path.Root("project"),
			r.providerProject)...)
		return
	}
	var prior types.String
	response.Diagnostics.Append(request.State.GetAttribute(ctx, path.Root("project"),
		&prior)...)
	if response.Diagnostics.HasError() {
		return
	}
	keep := r.providerProject == "" || r.sameProject(ctx, request, r.providerProject,
		&response.Diagnostics)
	if response.Diagnostics.HasError() {
		return
	}
	if keep {
		response.Diagnostics.Append(response.Plan.SetAttribute(ctx, path.Root("project"),
			prior)...)
		return
	}
	response.Diagnostics.Append(response.Plan.SetAttribute(ctx, path.Root("project"),
		r.providerProject)...)
	response.RequiresReplace = append(response.RequiresReplace, path.Root("project"))
}

// replaceOnProjectChange plans to replace the repository when the configuration
// moves it to the project named configured, as the API cannot move a repository.
// The configuration may name the project by key or by ID, so a change between the
// key and the ID of the repository's own project updates only the state.
func (r *PolicyRepoResource) replaceOnProjectChange(ctx context.Context,
	request resource.ModifyPlanRequest, response *resource.ModifyPlanResponse,
	configured string,
) {
	same := r.sameProject(ctx, request, configured, &response.Diagnostics)
	if same || response.Diagnostics.HasError() {
		return
	}
	response.RequiresReplace = append(response.RequiresReplace, path.Root("project"))
}

// sameProject reports whether to keep the repository of the prior state where it
// is for project: whether project names its project, or a project that does not
// exist yet. It compares project with the state's project argument first: as IDs
// when both have the form of an ID, which the API takes in any case and with or
// without dashes, and exactly otherwise, since two keys that differ only in case
// or dashes can name two projects. When they differ, it reads the repository by
// its ID in project: the API finds it only in its own project, and answers 404 in
// another. On that 404 it reads the project. A project that is not found, such as
// one that the same apply creates or a misspelt key, adds a warning on project and
// counts as the repository's own, so that Terraform plans an update and deletes
// nothing: when the apply has created the project, Terraform plans the repository
// again and fails the apply, as for a project that is unknown at plan; otherwise
// Update fails. Any other failed read adds an error on project to diags, rather
// than risk a replacement.
func (r *PolicyRepoResource) sameProject(ctx context.Context,
	request resource.ModifyPlanRequest, project string, diags *diag.Diagnostics,
) bool {
	var prior policyRepoModel
	diags.Append(request.State.Get(ctx, &prior)...)
	if diags.HasError() {
		return false
	}
	priorProject := prior.Project.ValueString()
	if project == priorProject || (common.HasIDForm(project) &&
		common.HasIDForm(priorProject) && common.SameID(project, priorProject)) {
		return true
	}
	_, err := r.client.read(ctx, project, prior.Id.ValueString())
	if err == nil {
		return true
	}
	key := prior.Key.ValueString()
	if !common.IsNotFoundErr(err) {
		diags.AddAttributeError(path.Root("project"), "Unable to read "+objectType,
			common.APIErrorDetail("read", objectType, key, err)+fmt.Sprintf("\n\nThe "+
				"provider reads the policy repository in the project %q to tell whether "+
				"it names the repository's own project, %q, or another one, which "+
				"replaces the repository.", project, priorProject))
		return false
	}
	err = r.client.readProject(ctx, project)
	switch {
	case common.IsNotFoundErr(err):
		diags.AddAttributeWarning(path.Root("project"), "Permit.io project not found",
			common.APIErrorDetail("read", "project", project, err)+fmt.Sprintf("\n\n"+
				"Terraform plans an update of the policy repository %q, which changes "+
				"nothing in Permit. If another resource creates the project %q in this "+
				"apply, Terraform fails the apply with \"Provider produced inconsistent "+
				"final plan\" once the project exists, and the next plan replaces the "+
				"repository in it. Otherwise the apply fails: set project to the key or "+
				"ID of an existing project. Until then the repository stays in its "+
				"project, %q.", key, project, priorProject))
		return true
	case err != nil:
		diags.AddAttributeError(path.Root("project"), "Unable to read project",
			common.APIErrorDetail("read", "project", project, err)+fmt.Sprintf("\n\n"+
				"The provider reads the project to tell whether it exists before it "+
				"moves the policy repository %q out of its project, %q.", key,
				priorProject))
	}
	return false
}

func (r *PolicyRepoResource) Create(ctx context.Context, request resource.CreateRequest,
	response *resource.CreateResponse,
) {
	var plan policyRepoModel
	response.Diagnostics.Append(request.Plan.Get(ctx, &plan)...)
	if response.Diagnostics.HasError() {
		return
	}

	project := plan.Project.ValueString()
	created, err := r.client.create(ctx, project, policyRepoCreate{
		Key:                   plan.Key.ValueString(),
		URL:                   plan.Url.ValueString(),
		MainBranchName:        plan.MainBranchName.ValueString(),
		ActivateWhenValidated: plan.ActivateWhenValidated.ValueBool(),
		Credentials: sshCredentials{
			Username:   plan.Credentials.Username.ValueString(),
			PrivateKey: plan.Credentials.PrivateKey.ValueString(),
			PublicKey:  plan.Credentials.PublicKey.ValueStringPointer(),
		},
	})
	if err != nil {
		response.Diagnostics.AddError("Unable to create "+objectType,
			createErrorDetail(project, plan.Key.ValueString(), err))
		return
	}

	// Permit checks a new repository later, so it is not the active one yet.
	response.Diagnostics.Append(response.State.Set(ctx,
		created.toModel(plan.Project, plan.privateKey(), false))...)
}

// Read refreshes the repository, which it reads by its project and ID, and whether
// it is the project's active repository. A repository that is not found is removed
// from the state.
func (r *PolicyRepoResource) Read(ctx context.Context, request resource.ReadRequest,
	response *resource.ReadResponse,
) {
	var state policyRepoModel
	response.Diagnostics.Append(request.State.Get(ctx, &state)...)
	if response.Diagnostics.HasError() {
		return
	}

	read, active, err := r.readWithActive(ctx, state.Project.ValueString(), state.repoRef())
	if err != nil {
		if common.IsNotFoundErr(err) {
			response.State.RemoveResource(ctx)
			return
		}
		response.Diagnostics.AddError("Unable to read "+objectType,
			common.APIErrorDetail("read", objectType, state.Key.ValueString(), err))
		return
	}

	response.Diagnostics.Append(response.State.Set(ctx,
		read.toModel(state.Project, state.privateKey(), active))...)
}

// Update changes only the state: the API cannot change a repository, so every
// argument but project and, after an import, the private key replaces it. It
// takes the project and the private key of the plan and reads the rest.
func (r *PolicyRepoResource) Update(ctx context.Context, request resource.UpdateRequest,
	response *resource.UpdateResponse,
) {
	var plan, state policyRepoModel
	response.Diagnostics.Append(request.Plan.Get(ctx, &plan)...)
	response.Diagnostics.Append(request.State.Get(ctx, &state)...)
	if response.Diagnostics.HasError() {
		return
	}

	read, active, err := r.readWithActive(ctx, plan.Project.ValueString(), state.repoRef())
	if err != nil {
		r.addUpdateError(ctx, &response.Diagnostics, plan, err)
		return
	}

	response.Diagnostics.Append(response.State.Set(ctx,
		read.toModel(plan.Project, plan.privateKey(), active))...)
}

// addUpdateError adds the error err of the read with which Update takes the
// repository of plan. On a 404 it reads the project of plan, to tell a project
// that does not exist, which ModifyPlan planned as an update with a warning, from
// a repository that is not in the project, and says what to do in each case.
func (r *PolicyRepoResource) addUpdateError(ctx context.Context, diags *diag.Diagnostics,
	plan policyRepoModel, err error,
) {
	key, project := plan.Key.ValueString(), plan.Project.ValueString()
	detail := common.APIErrorDetail("update", objectType, key, err)
	if !common.IsNotFoundErr(err) {
		diags.AddError("Unable to update "+objectType, detail)
		return
	}
	projectErr := r.client.readProject(ctx, project)
	switch {
	case common.IsNotFoundErr(projectErr):
		diags.AddAttributeError(path.Root("project"), "Permit.io project not found",
			common.APIErrorDetail("read", "project", project, projectErr)+fmt.Sprintf(
				"\n\nSet project to the key or ID of an existing project. The policy "+
					"repository %q stays in its project.", key))
		return
	case projectErr != nil:
		diags.AddError("Unable to update "+objectType, detail)
		return
	}
	diags.AddError("Unable to update "+objectType, detail+fmt.Sprintf("\n\nThe policy "+
		"repository is not in the project %q: it was deleted outside Terraform since "+
		"the plan, or is in another project. Run terraform plan or apply again, which "+
		"plans to create or replace it.", project))
}

// readWithActive reads the repository named repo in project, and whether it is
// the project's active repository.
func (r *PolicyRepoResource) readWithActive(ctx context.Context, project, repo string) (
	PolicyRepoRead, bool, error,
) {
	read, err := r.client.read(ctx, project, repo)
	if err != nil {
		return PolicyRepoRead{}, false, err
	}
	activeID, err := r.client.readActive(ctx, project)
	if err != nil {
		return PolicyRepoRead{}, false, fmt.Errorf("reading the project's active policy "+
			"repository: %w", err)
	}
	return read, activeID != "" && common.SameID(activeID, read.ID), nil
}

// Delete deletes the repository, also when it is the project's active one. A
// repository that is already gone counts as deleted.
func (r *PolicyRepoResource) Delete(ctx context.Context, request resource.DeleteRequest,
	response *resource.DeleteResponse,
) {
	var state policyRepoModel
	response.Diagnostics.Append(request.State.Get(ctx, &state)...)
	if response.Diagnostics.HasError() {
		return
	}

	err := r.client.delete(ctx, state.Project.ValueString(), state.repoRef())
	if err != nil && !common.IsNotFoundErr(err) {
		response.Diagnostics.AddError("Unable to delete "+objectType,
			common.APIErrorDetail("delete", objectType, state.Key.ValueString(), err))
		return
	}
}

// ImportState imports a repository by its project and its key or ID. The state of
// an imported repository has no private key until the next apply.
func (r *PolicyRepoResource) ImportState(ctx context.Context,
	request resource.ImportStateRequest, response *resource.ImportStateResponse,
) {
	common.ImportState(ctx, "project:key", request, response)
}

// createErrorDetail returns the detail of the error of a failed create of the
// repository with key key in project. On a conflict it says how to import a
// repository that exists; when the API refuses the API key, it says which keys can
// create one.
func createErrorDetail(project, key string, err error) string {
	detail := common.APIErrorDetail("create", objectType, key, err)
	var statusErr *common.APIStatusError
	if !errors.As(err, &statusErr) {
		return detail
	}
	switch statusErr.StatusCode() {
	case http.StatusConflict:
		return detail + fmt.Sprintf("\n\nThe project %q may already have a policy "+
			"repository with the key %q. To manage it with Terraform, import it instead "+
			"of creating it, with an import block or with:\n\n  terraform import "+
			"permitio_policy_repo.<name> %q", project, key, project+":"+key)
	case http.StatusUnauthorized, http.StatusForbidden:
		return detail + "\n\nManaging a policy repository needs a project-level or " +
			"organization-level API key of its project. An environment-level key " +
			"cannot create one."
	}
	return detail
}
