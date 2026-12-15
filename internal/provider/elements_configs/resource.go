// Package elements_configs implements permitio_elements_config, the configuration
// of a Permit Elements component, such as user management or an audit log, that
// an application embeds.
package elements_configs

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework-jsontypes/jsontypes"
	"github.com/hashicorp/terraform-plugin-framework-validators/mapvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/common"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/providerdata"
)

// Ensure the implementation satisfies the expected interfaces.
var (
	_ resource.Resource                = &ElementsConfigResource{}
	_ resource.ResourceWithConfigure   = &ElementsConfigResource{}
	_ resource.ResourceWithModifyPlan  = &ElementsConfigResource{}
	_ resource.ResourceWithImportState = &ElementsConfigResource{}
)

// objectType names an Elements config in diagnostics.
const objectType = "Elements config"

// keyForm is the API's pattern for the key of an Elements config.
var keyForm = regexp.MustCompile(`^[A-Za-z0-9\-_]+$`)

// elementsTypes are the Elements components a configuration can be for. Permit's
// operation_approval is left out: Permit adds actions and roles to the resource
// that its settings name, and may list those roles at levels or add settings of
// its own, which the state of this resource would not match.
var elementsTypes = []string{"user_management", "audit_log", "approval_flow",
	"approval_management"}

func NewElementsConfigResource() resource.Resource {
	return &ElementsConfigResource{}
}

// ElementsConfigResource is permitio_elements_config.
type ElementsConfigResource struct {
	client elementsConfigClient
}

func (r *ElementsConfigResource) Configure(ctx context.Context,
	request resource.ConfigureRequest, response *resource.ConfigureResponse,
) {
	data := providerdata.Configure(ctx, request, response)
	if data == nil {
		return
	}
	r.client = elementsConfigClient{api: data.API}
}

func (r *ElementsConfigResource) Metadata(_ context.Context, request resource.MetadataRequest,
	response *resource.MetadataResponse,
) {
	response.TypeName = request.ProviderTypeName + "_elements_config"
}

func (r *ElementsConfigResource) Schema(_ context.Context, _ resource.SchemaRequest,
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
		MarkdownDescription: "Manages the configuration of a Permit Elements component, " +
			"such as user management or an audit log, that an application embeds: its " +
			"settings and the permission level each role has in it.\n\n" +
			"~> **Early access:** Permit's Elements configuration API is in early access " +
			"(EAP), so its behavior can change between Permit releases. See [the " +
			"documentation](https://api.permit.io/v2/redoc#tag/Elements-Configs-(EAP)) " +
			"for more information.",
		Attributes: map[string]schema.Attribute{
			"id":              computedID("The ID Permit assigns to the configuration."),
			"organization_id": computedID("The ID of the organization the configuration is in."),
			"project_id":      computedID("The ID of the project the configuration is in."),
			"environment_id":  computedID("The ID of the environment the configuration is in."),
			"key": schema.StringAttribute{
				MarkdownDescription: "The key that identifies the configuration in the " +
					"environment, and that an application embeds the component by. It " +
					"holds letters, digits, `-` and `_`. Changing it replaces the " +
					"configuration.",
				Required: true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
				Validators: []validator.String{
					stringvalidator.RegexMatches(keyForm,
						"must hold only letters, digits, - and _"),
				},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "The name of the configuration.",
				Required:            true,
			},
			"elements_type": schema.StringAttribute{
				MarkdownDescription: "The component the configuration is for: " +
					"`user_management`, `audit_log`, `approval_flow` or " +
					"`approval_management`. `operation_approval` is not supported: " +
					"Permit adds actions and roles to the resource that such a " +
					"configuration names. Changing it replaces the configuration.",
				Required: true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
				Validators: []validator.String{stringvalidator.OneOf(elementsTypes...)},
			},
			"settings": schema.StringAttribute{
				MarkdownDescription: "The settings of the component in JSON format, such " +
					"as `jsonencode({ configureType = \"RBAC\" })`. A JSON object whose " +
					"values are strings, whole numbers or booleans. Permit stores `true` " +
					"and `false` as `1` and `0`; the provider reads them back as the " +
					"booleans of the configuration. A string of digits is rejected, " +
					"because Permit stores it as a number. Differences in whitespace and " +
					"key order from the object Permit returns do not show as changes. " +
					"Removing it clears the settings in Permit. An import has no " +
					"configuration to read them back as, so its state holds `1` and `0`, " +
					"and the first plan after an import updates boolean settings in place.",
				Optional:   true,
				CustomType: jsontypes.NormalizedType{},
				Validators: []validator.String{
					common.JSONObject("Invalid Elements settings",
						"settings must be a JSON object, such as "+
							"jsonencode({ configureType = \"RBAC\" }) returns, not %s. Leave "+
							"the argument out for a configuration without settings."),
					settingsValidator{},
				},
			},
			"email_notifications": schema.BoolAttribute{
				MarkdownDescription: "Whether Permit sends email notifications to the " +
					"users of the component through the email provider set in Permit. " +
					"Defaults to `false`.",
				Optional: true,
				Computed: true,
				Default:  booldefault.StaticBool(false),
			},
			"roles_to_levels": schema.MapAttribute{
				MarkdownDescription: "The permission level each role has in the " +
					"component: a map from a level, `LEVEL_1` to `LEVEL_4` or `HIDDEN`, " +
					"to the keys of the roles at that level, such as " +
					"`{ LEVEL_1 = [\"admin\"], LEVEL_2 = [\"viewer\"] }`. A role is at " +
					"one level at most. A role removed from the map is taken off its " +
					"level in Permit. " + common.KeyOnlyNote,
				ElementType: levelSetType,
				Optional:    true,
				Validators: []validator.Map{
					mapvalidator.KeysAre(stringvalidator.OneOf(configurableLevels...)),
					mapvalidator.ValueSetsAre(
						setvalidator.SizeAtLeast(1),
						setvalidator.ValueStringsAre(common.KeyNotID("permitio_role")),
					),
					oneLevelPerRole{},
				},
			},
			"webhook": schema.SingleNestedAttribute{
				MarkdownDescription: "The webhook Permit calls for the component. Permit " +
					"cannot remove the webhook of a configuration, so removing this " +
					"argument replaces the configuration, and so does a webhook that is " +
					"known only at apply, such as a conditional on an attribute of a " +
					"resource that the same apply creates, since it can turn out null.",
				Optional: true,
				Attributes: map[string]schema.Attribute{
					"url": schema.StringAttribute{
						MarkdownDescription: "The URL Permit calls.",
						Required:            true,
					},
					"bearer_token": schema.StringAttribute{
						MarkdownDescription: "The bearer token Permit sends with each " +
							"call. Permit never returns it, so the state keeps the value " +
							"of the configuration, and a change made outside Terraform " +
							"does not show; an imported configuration has none until " +
							"the next apply. It is sensitive: Terraform hides it in plan " +
							"output, but stores it in plain text in the state. Take it " +
							"from a variable marked `sensitive = true` rather than " +
							"writing it in the configuration.",
						Optional:  true,
						Sensitive: true,
					},
				},
			},
			"is_active": schema.BoolAttribute{
				MarkdownDescription: "Whether the component is in use: Permit sets it " +
					"once an application loads the component.",
				Computed: true,
				PlanModifiers: []planmodifier.Bool{
					boolplanmodifier.UseStateForUnknown(),
				},
			},
		},
	}
}

func (r *ElementsConfigResource) Create(ctx context.Context, request resource.CreateRequest,
	response *resource.CreateResponse,
) {
	var plan elementsConfigModel
	response.Diagnostics.Append(request.Plan.Get(ctx, &plan)...)
	if response.Diagnostics.HasError() {
		return
	}

	key := plan.Key.ValueString()
	if err := r.client.create(ctx, plan); err != nil {
		response.Diagnostics.AddError("Unable to create "+objectType,
			createErrorDetail(key, err))
		return
	}
	created, err := r.client.read(ctx, key, plan)
	if err != nil {
		response.Diagnostics.AddError("Unable to read "+objectType,
			common.APIErrorDetail("read", objectType, key, err)+
				"\n\nPermit created the configuration, but the provider could not read "+
				"it back. It stays in the state, tainted, so the next apply replaces "+
				"it; run terraform untaint to keep it instead.")
		response.Diagnostics.Append(response.State.Set(ctx, unreadModel(plan))...)
		return
	}

	response.Diagnostics.Append(response.State.Set(ctx, created)...)
}

// createErrorDetail returns the detail of the error of a failed create of the
// Elements config with key key. On a conflict it says how to import a
// configuration that exists.
func createErrorDetail(key string, err error) string {
	detail := common.APIErrorDetail("create", objectType, key, err)
	var statusErr *common.APIStatusError
	if !errors.As(err, &statusErr) || statusErr.StatusCode() != http.StatusConflict {
		return detail
	}
	return detail + fmt.Sprintf("\n\nThe environment may already have an Elements "+
		"config with the key %q. To manage it with Terraform, import it instead of "+
		"creating it, with an import block or with:\n\n  terraform import "+
		"permitio_elements_config.<name> %q", key, key)
}

// unreadModel returns the state of a configuration that Permit created from plan
// but that the provider could not read back: plan, with the attributes Permit
// computes empty, which the next refresh reads.
func unreadModel(plan elementsConfigModel) elementsConfigModel {
	plan.Id = types.StringValue("")
	plan.OrganizationId = types.StringValue("")
	plan.ProjectId = types.StringValue("")
	plan.EnvironmentId = types.StringValue("")
	plan.IsActive = types.BoolValue(false)
	return plan
}

func (r *ElementsConfigResource) Read(ctx context.Context, request resource.ReadRequest,
	response *resource.ReadResponse,
) {
	var state elementsConfigModel
	response.Diagnostics.Append(request.State.Get(ctx, &state)...)
	if response.Diagnostics.HasError() {
		return
	}

	key := state.Key.ValueString()
	read, err := r.client.read(ctx, key, state)
	if err != nil {
		if common.IsNotFoundErr(err) {
			response.State.RemoveResource(ctx)
			return
		}
		response.Diagnostics.AddError("Unable to read "+objectType,
			common.APIErrorDetail("read", objectType, key, err))
		return
	}

	response.Diagnostics.Append(response.State.Set(ctx, read)...)
}

func (r *ElementsConfigResource) Update(ctx context.Context, request resource.UpdateRequest,
	response *resource.UpdateResponse,
) {
	var plan, state elementsConfigModel
	response.Diagnostics.Append(request.Plan.Get(ctx, &plan)...)
	response.Diagnostics.Append(request.State.Get(ctx, &state)...)
	if response.Diagnostics.HasError() {
		return
	}

	key := plan.Key.ValueString()
	if err := r.client.update(ctx, plan, state); err != nil {
		response.Diagnostics.AddError("Unable to update "+objectType,
			common.APIErrorDetail("update", objectType, key, err))
		return
	}
	updated, err := r.client.read(ctx, key, plan)
	if err != nil {
		response.Diagnostics.AddError("Unable to read "+objectType,
			common.APIErrorDetail("read", objectType, key, err)+
				"\n\nPermit updated the configuration, but the provider could not read "+
				"it back. The next refresh reads it from Permit; a changed webhook "+
				"bearer_token, which Permit never returns, shows as a change again.")
		return
	}

	response.Diagnostics.Append(response.State.Set(ctx, updated)...)
}

func (r *ElementsConfigResource) Delete(ctx context.Context, request resource.DeleteRequest,
	response *resource.DeleteResponse,
) {
	var state elementsConfigModel
	response.Diagnostics.Append(request.State.Get(ctx, &state)...)
	if response.Diagnostics.HasError() {
		return
	}

	key := state.Key.ValueString()
	if err := r.client.delete(ctx, key); err != nil && !common.IsNotFoundErr(err) {
		response.Diagnostics.AddError("Unable to delete "+objectType,
			common.APIErrorDetail("delete", objectType, key, err))
		return
	}
}

// ModifyPlan replaces a configuration whose webhook the plan removes, or leaves
// unknown, since it can be null at apply: the API keeps the webhook of a
// configuration an update leaves without one.
func (r *ElementsConfigResource) ModifyPlan(ctx context.Context,
	request resource.ModifyPlanRequest, response *resource.ModifyPlanResponse,
) {
	if request.State.Raw.IsNull() || request.Plan.Raw.IsNull() {
		return
	}
	var stateWebhook, planWebhook types.Object
	webhook := path.Root("webhook")
	response.Diagnostics.Append(request.State.GetAttribute(ctx, webhook, &stateWebhook)...)
	response.Diagnostics.Append(request.Plan.GetAttribute(ctx, webhook, &planWebhook)...)
	if response.Diagnostics.HasError() {
		return
	}
	if !stateWebhook.IsNull() && (planWebhook.IsNull() || planWebhook.IsUnknown()) {
		response.RequiresReplace = append(response.RequiresReplace, webhook)
	}
}

// ImportState imports an Elements config by its key.
func (r *ElementsConfigResource) ImportState(ctx context.Context,
	request resource.ImportStateRequest, response *resource.ImportStateResponse,
) {
	common.ImportState(ctx, "key", request, response)
}
