// Package api_keys implements permitio_api_key, an API key of a Permit.io
// organization, project or environment, and data.permitio_environment_api_key,
// the API key that Permit makes for each environment.
package api_keys

import (
	"context"
	"errors"
	"fmt"
	"net/http"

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
	_ resource.Resource                   = &APIKeyResource{}
	_ resource.ResourceWithConfigure      = &APIKeyResource{}
	_ resource.ResourceWithImportState    = &APIKeyResource{}
	_ resource.ResourceWithModifyPlan     = &APIKeyResource{}
	_ resource.ResourceWithValidateConfig = &APIKeyResource{}
)

// objectType names an API key in diagnostics.
const objectType = "API key"

// The object types of an API key: the organization, project or environment it
// belongs to.
const (
	objectTypeOrganization = "org"
	objectTypeProject      = "project"
	objectTypeEnvironment  = "env"
)

func NewAPIKeyResource() resource.Resource {
	return &APIKeyResource{}
}

// APIKeyResource is permitio_api_key.
type APIKeyResource struct {
	client apiKeyClient
}

// Configure takes the provider's data, which need not have an environment: an
// organization-level or project-level key can create API keys.
func (r *APIKeyResource) Configure(ctx context.Context, request resource.ConfigureRequest,
	response *resource.ConfigureResponse,
) {
	data := providerdata.ConfigureWithoutEnvironment(ctx, request, response)
	if data == nil {
		return
	}
	r.client = apiKeyClient{api: data.API}
}

func (r *APIKeyResource) Metadata(_ context.Context, request resource.MetadataRequest,
	response *resource.MetadataResponse,
) {
	response.TypeName = request.ProviderTypeName + "_api_key"
}

func (r *APIKeyResource) Schema(_ context.Context, _ resource.SchemaRequest,
	response *resource.SchemaResponse,
) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	keep := []planmodifier.String{stringplanmodifier.UseNonNullStateForUnknown()}
	notEmpty := []validator.String{stringvalidator.LengthAtLeast(1)}
	response.Schema = schema.Schema{
		MarkdownDescription: "Manages an API key of a Permit.io organization, project or " +
			"environment, such as a key for a CI job or for the PDPs of an environment " +
			"that the configuration creates. The Permit API cannot change an API key, so " +
			"a change to any argument replaces it: Terraform deletes the key and creates " +
			"another, with a new secret, and whatever uses the old secret stops working. " +
			"The one exception is a change of `project` or `environment` between the key " +
			"and the ID of the same project or environment, which changes only the " +
			"state.\n\n" +
			"The provider's API key must be an admin key whose scope covers the new " +
			"key: an organization-level key for a key of the organization, a key of the " +
			"organization or of the project for a key of the project, and a key of the " +
			"organization, of the project or of the environment for a key of the " +
			"environment. The new key is a member key in the organization of the " +
			"provider's API key. When Permit creates a key of an environment " +
			"with the `write` or `admin` access level, it also adds a PDP configuration " +
			"to the environment for it.\n\n" +
			"The key's secret is stored in plain text in the Terraform state, as is " +
			"every attribute: keep the state where only those who may use the key can " +
			"read it. Rotating the secret is not managed: Permit's rotation gives the " +
			"key a new secret, which the next refresh reads into the state. See " +
			"[the documentation](https://api.permit.io/v2/redoc#tag/API-Keys) for more " +
			"information.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "The ID Permit assigns to the API key, with which " +
					"it is imported.",
				Computed:      true,
				PlanModifiers: keep,
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "The name of the API key, which Permit shows in " +
					"its list of keys. Changing it replaces the key. Must not be empty.",
				Optional:      true,
				PlanModifiers: replace,
				Validators:    notEmpty,
			},
			"object_type": schema.StringAttribute{
				MarkdownDescription: "What the key belongs to: `org` for the organization " +
					"of the provider's API key, `project` for the project that `project` " +
					"names, or `env` for the environment that `project` and `environment` " +
					"name. A key of the organization takes neither, a key of a project " +
					"takes `project` only, and a key of an environment takes both. " +
					"Changing it replaces the key.",
				Required:      true,
				PlanModifiers: replace,
				Validators: []validator.String{
					stringvalidator.OneOf(objectTypeOrganization, objectTypeProject,
						objectTypeEnvironment),
				},
			},
			"project": schema.StringAttribute{
				MarkdownDescription: "The key or ID of the project that the key, or " +
					"its environment, belongs to, such as `billing`. Required when " +
					"`object_type` is `project` or `env`, and not allowed when it is " +
					"`org`. The provider reads the project to send its ID, and an import " +
					"sets its key. Changing it to another project replaces the key; " +
					"changing it between the key and the ID of the same project does " +
					"not. When its value is known only during the apply, such as an " +
					"attribute of a resource that the same apply creates, Terraform plans " +
					"to replace the key. Must not be empty.",
				Optional:   true,
				Validators: notEmpty,
			},
			"environment": schema.StringAttribute{
				MarkdownDescription: "The key or ID of the environment, in `project`, " +
					"that the key belongs to, such as `permitio_environment.staging.key`. " +
					"Required when `object_type` is `env`, and not allowed otherwise. The " +
					"provider reads the environment to send its ID, and an import sets " +
					"its key. Changing it to another environment replaces the key; " +
					"changing it between the key and the ID of the same environment does " +
					"not. When its value is known only during the apply, Terraform plans " +
					"to replace the key. Must not be empty.",
				Optional:   true,
				Validators: notEmpty,
			},
			"access_level": schema.StringAttribute{
				MarkdownDescription: "What the key may do in what it belongs to: " +
					"`admin`, `write` or `read`. Changing it replaces the key.",
				Required:      true,
				PlanModifiers: replace,
				Validators: []validator.String{
					stringvalidator.OneOf("admin", "write", "read"),
				},
			},
			"secret": schema.StringAttribute{
				MarkdownDescription: "The secret of the API key, which a client sends " +
					"to the Permit API or a PDP to authenticate, such as " +
					"`permit_key_...`. It is stored in plain text in the state.",
				Computed:      true,
				Sensitive:     true,
				PlanModifiers: keep,
			},
			"created_at": schema.StringAttribute{
				MarkdownDescription: "When Permit created the API key, as an RFC 3339 " +
					"timestamp.",
				Computed:      true,
				PlanModifiers: keep,
			},
		},
	}
}

// scopeArguments are the arguments that each object type takes: project and
// environment, in that order.
var scopeArguments = map[string][2]bool{
	objectTypeOrganization: {false, false},
	objectTypeProject:      {true, false},
	objectTypeEnvironment:  {true, true},
}

// ValidateConfig checks that project and environment are set as object_type
// needs: neither for a key of the organization, project only for a key of a
// project, and both for a key of an environment. It skips the check while
// object_type is unknown, and skips each argument while it is unknown.
func (r *APIKeyResource) ValidateConfig(ctx context.Context,
	request resource.ValidateConfigRequest, response *resource.ValidateConfigResponse,
) {
	var config apiKeyModel
	response.Diagnostics.Append(request.Config.Get(ctx, &config)...)
	if response.Diagnostics.HasError() || config.ObjectType.IsUnknown() ||
		config.ObjectType.IsNull() {
		return
	}
	kind := config.ObjectType.ValueString()
	needed, known := scopeArguments[kind]
	if !known {
		return
	}
	for i, argument := range []struct {
		name  string
		value types.String
	}{{"project", config.Project}, {"environment", config.Environment}} {
		switch {
		case argument.value.IsUnknown():
		case needed[i] && argument.value.IsNull():
			response.Diagnostics.AddAttributeError(path.Root(argument.name),
				"Missing "+argument.name,
				fmt.Sprintf("An API key with object_type %q belongs to %s, so it needs "+
					"%s: set it to the key of the %s.", kind, scopeName(kind),
					argument.name, argument.name))
		case !needed[i] && !argument.value.IsNull():
			response.Diagnostics.AddAttributeError(path.Root(argument.name),
				"Unexpected "+argument.name,
				fmt.Sprintf("An API key with object_type %q belongs to %s, which takes "+
					"no %s: remove %s, or set object_type to the type of key to create.",
					kind, scopeName(kind), argument.name, argument.name))
		}
	}
}

// scopeName names what an API key of the object type kind belongs to.
func scopeName(kind string) string {
	switch kind {
	case objectTypeOrganization:
		return "the organization"
	case objectTypeProject:
		return "a project"
	default:
		return "an environment"
	}
}

func (r *APIKeyResource) Create(ctx context.Context, request resource.CreateRequest,
	response *resource.CreateResponse,
) {
	var plan apiKeyModel
	response.Diagnostics.Append(request.Plan.Get(ctx, &plan)...)
	if response.Diagnostics.HasError() {
		return
	}

	body := apiKeyCreate{
		OrganizationID: r.client.api.OrganizationID(),
		Name:           plan.Name.ValueStringPointer(),
		ObjectType:     plan.ObjectType.ValueString(),
		AccessLevel:    plan.AccessLevel.ValueString(),
	}
	scope, failed, err := r.readScope(ctx, plan)
	if err != nil {
		addScopeError(&response.Diagnostics, failed, plan, err)
		return
	}
	body.ProjectID, body.EnvironmentID = scope.projectID, scope.environmentID
	created, err := r.client.create(ctx, body)
	if err != nil {
		response.Diagnostics.AddError("Unable to create "+objectType,
			createErrorDetail(plan.Name.ValueString(), err))
		return
	}

	plan.Id = types.StringValue(created.ID)
	plan.Secret = types.StringPointerValue(created.Secret)
	plan.CreatedAt = types.StringValue(created.CreatedAt)
	response.Diagnostics.Append(response.State.Set(ctx, plan)...)
}

// scopeIDs are the IDs of the project and environment of an API key, each "" when
// the key does not belong to one.
type scopeIDs struct {
	projectID, environmentID string
}

// readScope returns the IDs of the project and environment that model names, by
// key or ID, as its object type needs: it reads the project of a key of a project,
// and the environment of a key of an environment, which holds the ID of its
// project too. When a read fails, or the environment read is of another project
// than the one model names, it returns the attribute that failed, project or
// environment, and the error.
func (r *APIKeyResource) readScope(ctx context.Context, model apiKeyModel) (
	scopeIDs, string, error,
) {
	project, environment := model.Project.ValueString(), model.Environment.ValueString()
	switch model.ObjectType.ValueString() {
	case objectTypeProject:
		read, err := r.client.readProject(ctx, project)
		if err != nil {
			return scopeIDs{}, "project", err
		}
		return scopeIDs{projectID: read.ID}, "", nil
	case objectTypeEnvironment:
		read, err := r.client.readEnvironment(ctx, project, environment)
		if err != nil {
			return scopeIDs{}, "environment", err
		}
		failed, err := r.checkEnvironmentProject(ctx, project, read)
		if err != nil {
			return scopeIDs{}, failed, err
		}
		return scopeIDs{projectID: read.ProjectID, environmentID: read.ID}, "", nil
	}
	return scopeIDs{}, "", nil
}

// wrongProjectError is the error of an environment that the API found in a
// project, named by key or ID, that it does not belong to.
type wrongProjectError struct {
	environmentID, project, projectID, ownerID string
}

func (e *wrongProjectError) Error() string {
	return fmt.Sprintf("the Permit.io API found the environment %s in the project %q, the "+
		"project %s, but it is an environment of the project %s", e.environmentID, e.project,
		e.projectID, e.ownerID)
}

// checkEnvironmentProject checks that environment, which the API found in the
// project named project by key or ID, belongs to that project. The API finds an
// environment only in its own project; this keeps the provider from creating a
// key in an environment of another project if it did not. A project named by key
// is read to compare its ID. It returns the attribute that failed and the error.
func (r *APIKeyResource) checkEnvironmentProject(ctx context.Context, project string,
	environment ScopeObject,
) (string, error) {
	if environment.ProjectID == "" || common.SameID(environment.ProjectID, project) {
		return "", nil
	}
	read, err := r.client.readProject(ctx, project)
	if err != nil {
		return "project", err
	}
	if common.SameID(read.ID, environment.ProjectID) {
		return "", nil
	}
	return "environment", &wrongProjectError{environmentID: environment.ID, project: project,
		projectID: read.ID, ownerID: environment.ProjectID}
}

// addScopeError adds the error err of the read of the attribute, project or
// environment, that plan names, which failed before the create of an API key.
func addScopeError(diags *diag.Diagnostics, attribute string, plan apiKeyModel, err error) {
	value := plan.Project.ValueString()
	what := fmt.Sprintf("project %q", value)
	if attribute == "environment" {
		value = plan.Environment.ValueString()
		what = fmt.Sprintf("environment %q in the project %q", value,
			plan.Project.ValueString())
	}
	var wrongProject *wrongProjectError
	if errors.As(err, &wrongProject) {
		diags.AddAttributeError(path.Root(attribute), "Wrong Permit.io environment",
			fmt.Sprintf("Unable to create %s in the %s: %v. Set environment to the key or "+
				"ID of an environment of the project %q.", objectType, what, err,
				plan.Project.ValueString()))
		return
	}
	if common.IsNotFoundErr(err) {
		diags.AddAttributeError(path.Root(attribute), "Permit.io "+attribute+" not found",
			common.APIErrorDetail("read", attribute, value, err)+fmt.Sprintf("\n\nThe "+
				"Permit.io API has no %s that the provider's API key can read. Set %s to "+
				"the key of an existing %s that the provider's API key covers.", what,
				attribute, attribute))
		return
	}
	diags.AddAttributeError(path.Root(attribute), "Unable to create "+objectType,
		common.APIErrorDetail("read", attribute, value, err)+fmt.Sprintf("\n\nThe "+
			"provider reads the %s to send its ID in the request that creates the API "+
			"key.", what))
}

// ModifyPlan plans to replace the API key when the configuration moves it to
// another project or environment, as the API cannot move a key. The configuration
// may name them by key or by ID, and an import sets their keys, so a change
// between the key and the ID of the key's own project and environment is not a
// move: it updates the state only. A change that replaces the key anyway, of its
// name, object type or access level, needs no check.
func (r *APIKeyResource) ModifyPlan(ctx context.Context, request resource.ModifyPlanRequest,
	response *resource.ModifyPlanResponse,
) {
	if request.State.Raw.IsNull() || request.Plan.Raw.IsNull() {
		return
	}
	var prior, plan apiKeyModel
	response.Diagnostics.Append(request.State.Get(ctx, &prior)...)
	response.Diagnostics.Append(request.Plan.Get(ctx, &plan)...)
	if response.Diagnostics.HasError() {
		return
	}
	changed := path.Paths{}
	if !plan.Project.Equal(prior.Project) {
		changed = append(changed, path.Root("project"))
	}
	if !plan.Environment.Equal(prior.Environment) {
		changed = append(changed, path.Root("environment"))
	}
	replacedAnyway := !plan.Name.Equal(prior.Name) || !plan.ObjectType.Equal(prior.ObjectType) ||
		!plan.AccessLevel.Equal(prior.AccessLevel)
	if len(changed) == 0 || replacedAnyway {
		response.RequiresReplace = append(response.RequiresReplace, changed...)
		return
	}
	same := r.sameScope(ctx, prior, plan, &response.Diagnostics)
	if !same && !response.Diagnostics.HasError() {
		response.RequiresReplace = append(response.RequiresReplace, changed...)
	}
}

// sameScope reports whether plan names the project and environment of the API
// key prior, which has the same object type: it reads those that each names and
// compares their IDs. Values known only during the apply, and a project or
// environment that is not found, such as one that the same apply creates, count
// as another. Any other failed read adds an error to diags, rather than risk a
// replacement.
func (r *APIKeyResource) sameScope(ctx context.Context, prior, plan apiKeyModel,
	diags *diag.Diagnostics,
) bool {
	if plan.Project.IsUnknown() || plan.Environment.IsUnknown() {
		return false
	}
	var ids [2]scopeIDs
	for i, model := range []apiKeyModel{prior, plan} {
		scope, failed, err := r.readScope(ctx, model)
		if common.IsNotFoundErr(err) {
			return false
		}
		if err != nil {
			value := model.Project.ValueString()
			if failed == "environment" {
				value = model.Environment.ValueString()
			}
			diags.AddAttributeError(path.Root(failed), "Unable to plan "+objectType,
				common.APIErrorDetail("read", failed, value, err)+"\n\nThe provider reads "+
					"the project and environment that the state and the configuration "+
					"name, to replace the API key only when the configuration moves it "+
					"to another project or environment.")
			return false
		}
		ids[i] = scope
	}
	return ids[0] == ids[1]
}

// createErrorDetail returns the detail of the error of a failed create of the API
// key named name. When the API refuses the provider's API key, it says which keys
// can create one.
func createErrorDetail(name string, err error) string {
	detail := common.APIErrorDetail("create", objectType, name, err)
	var statusErr *common.APIStatusError
	if errors.As(err, &statusErr) && (statusErr.StatusCode() == http.StatusUnauthorized ||
		statusErr.StatusCode() == http.StatusForbidden) {
		return detail + "\n\nCreating an API key needs a provider API key with the admin " +
			"access level whose scope covers the new key: the organization for a key " +
			"of the organization, the organization or the project for a key of a " +
			"project, and the organization, the project or the environment for a key " +
			"of an environment."
	}
	return detail
}

// Read refreshes the API key, which it reads by its ID. A key that is not found is
// removed from the state. The project and environment are kept as the
// configuration names them; after an import, which sets neither, Read sets the
// keys of those the API key belongs to.
func (r *APIKeyResource) Read(ctx context.Context, request resource.ReadRequest,
	response *resource.ReadResponse,
) {
	var state apiKeyModel
	response.Diagnostics.Append(request.State.Get(ctx, &state)...)
	if response.Diagnostics.HasError() {
		return
	}

	read, err := r.client.read(ctx, state.Id.ValueString())
	if err != nil {
		if common.IsNotFoundErr(err) {
			response.State.RemoveResource(ctx)
			return
		}
		response.Diagnostics.AddError("Unable to read "+objectType,
			common.APIErrorDetail("read", objectType, state.label(), err))
		return
	}

	refreshed := apiKeyModel{
		Id:          types.StringValue(read.ID),
		Name:        types.StringPointerValue(read.Name),
		ObjectType:  types.StringValue(read.ObjectType),
		Project:     state.Project,
		Environment: state.Environment,
		AccessLevel: types.StringValue(read.AccessLevel),
		Secret:      types.StringPointerValue(read.Secret),
		CreatedAt:   types.StringValue(read.CreatedAt),
	}
	if state.Project.IsNull() && !r.readScopeKeys(ctx, read, &refreshed, &response.Diagnostics) {
		return
	}
	response.Diagnostics.Append(response.State.Set(ctx, refreshed)...)
}

// readScopeKeys sets the keys of the project and environment that the API key read
// belongs to in model, which the import of the key needs: the API names them by
// ID. It reads each. It adds an error to diags and returns false when a read
// fails.
func (r *APIKeyResource) readScopeKeys(ctx context.Context, read APIKeyRead,
	model *apiKeyModel, diags *diag.Diagnostics,
) bool {
	if read.ProjectID == nil {
		return true
	}
	projectID := *read.ProjectID
	project, err := r.client.readProject(ctx, projectID)
	if err != nil {
		diags.AddError("Unable to read "+objectType,
			common.APIErrorDetail("read", "project", projectID, err)+fmt.Sprintf("\n\nThe "+
				"provider reads the project of the API key %q to set project to its key.",
				read.ID))
		return false
	}
	model.Project = types.StringValue(project.Key)
	if read.EnvironmentID == nil {
		return true
	}
	environmentID := *read.EnvironmentID
	environment, err := r.client.readEnvironment(ctx, projectID, environmentID)
	if err != nil {
		diags.AddError("Unable to read "+objectType,
			common.APIErrorDetail("read", "environment", environmentID, err)+
				fmt.Sprintf("\n\nThe provider reads the environment of the API key %q to "+
					"set environment to its key.", read.ID))
		return false
	}
	model.Environment = types.StringValue(environment.Key)
	return true
}

// Update sets the state to the plan, without a request: ModifyPlan replaces the
// API key on every change but one of project or environment between the key and
// the ID of the same project or environment, which changes only how the state
// names them.
func (r *APIKeyResource) Update(ctx context.Context, request resource.UpdateRequest,
	response *resource.UpdateResponse,
) {
	var plan apiKeyModel
	response.Diagnostics.Append(request.Plan.Get(ctx, &plan)...)
	if response.Diagnostics.HasError() {
		return
	}
	response.Diagnostics.Append(response.State.Set(ctx, plan)...)
}

// Delete deletes the API key. A key that is already gone counts as deleted.
func (r *APIKeyResource) Delete(ctx context.Context, request resource.DeleteRequest,
	response *resource.DeleteResponse,
) {
	var state apiKeyModel
	response.Diagnostics.Append(request.State.Get(ctx, &state)...)
	if response.Diagnostics.HasError() {
		return
	}

	err := r.client.delete(ctx, state.Id.ValueString())
	if err != nil && !common.IsNotFoundErr(err) {
		response.Diagnostics.AddError("Unable to delete "+objectType,
			common.APIErrorDetail("delete", objectType, state.label(), err))
		return
	}
}

// ImportState imports an API key by its ID. Read then sets its arguments, the keys
// of its project and environment included.
func (r *APIKeyResource) ImportState(ctx context.Context,
	request resource.ImportStateRequest, response *resource.ImportStateResponse,
) {
	common.ImportState(ctx, "id", request, response)
}
