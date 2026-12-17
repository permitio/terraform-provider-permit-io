package proxy_configs

import (
	"context"
	"fmt"
	"maps"
	"math"
	"slices"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/resourcevalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/permitio/permit-golang/v2/models"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/common"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/providerdata"
)

var (
	_ resource.Resource                = &proxyConfigResource{}
	_ resource.ResourceWithConfigure   = &proxyConfigResource{}
	_ resource.ResourceWithImportState = &proxyConfigResource{}
)

func NewProxyConfigResource() resource.Resource {
	return &proxyConfigResource{}
}

type proxyConfigResource struct {
	client proxyConfigClient
}

func (c *proxyConfigResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_proxy_config"
}

func (c *proxyConfigResource) Configure(
	ctx context.Context, request resource.ConfigureRequest, response *resource.ConfigureResponse,
) {
	data := providerdata.Configure(ctx, request, response)
	if data == nil {
		return
	}
	// The create, read and update go through the provider's own connection, not
	// through the SDK.
	c.client = proxyConfigClient{client: data.Client, api: data.API}
}

func (c *proxyConfigResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages a proxy config: how the Permit Proxy authenticates to a " +
			"backend service, and which requests to it map to which resource actions. See " +
			"[the documentation](https://api.permit.io/v2/redoc#tag/Proxy-Config/operation/" +
			"create_proxy_config) for more information about proxy configs.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Unique id of the proxy config",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseNonNullStateForUnknown(),
				},
			},
			"organization_id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Unique id of the organization that owns the proxy config",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseNonNullStateForUnknown(),
				},
			},
			"project_id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Unique id of the project that owns the proxy config",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseNonNullStateForUnknown(),
				},
			},
			"environment_id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Unique id of the environment that owns the proxy config",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseNonNullStateForUnknown(),
				},
			},
			"key": schema.StringAttribute{
				MarkdownDescription: "The key of the proxy config. Changing it replaces the " +
					"proxy config.",
				Required: true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "The name of the proxy config, for example: 'Stripe API'",
				Required:            true,
			},
			"auth_mechanism": schema.StringAttribute{
				MarkdownDescription: "Enum: \"Bearer\" \"Basic\" \"Headers\"\n" +
					"Proxy config auth mechanism will define the authentication mechanism " +
					"that will be used to authenticate the request.\n\n" +
					"Bearer injects `auth_secret.bearer` into the Authorization header as a " +
					"Bearer token,\n\n" +
					"Basic injects `auth_secret.basic` into the Authorization header as a " +
					"Basic user:password.\n\n" +
					"Headers injects each header of `auth_secret.headers` into the request.",
				Required: true,
			},
			"auth_secret": schema.SingleNestedAttribute{
				Required:  true,
				Sensitive: true,
				MarkdownDescription: "Proxy config secret is set to enable the Permit Proxy to " +
					"make proxied requests to the backend service. Set the attribute that " +
					"`auth_mechanism` names: `bearer`, `basic` or `headers`; only one of them " +
					"may be set. Its values are sensitive: Terraform " +
					"hides them in plan output, and an output that references one must be " +
					"marked `sensitive = true`. Terraform still stores them in plain text in " +
					"the state. Take them from a variable marked `sensitive = true` rather " +
					"than writing them in the configuration. The Permit API returns the " +
					"secret only to an API key that may update the proxy config, and " +
					"`********` to any other. With any other key, the provider keeps the " +
					"secret the state has, so Terraform doesn't detect a secret changed " +
					"outside Terraform, and an import leaves `auth_secret` out of the state " +
					"until the next apply sets it.",
				Attributes: map[string]schema.Attribute{
					"bearer": schema.StringAttribute{
						Optional: true,
						MarkdownDescription: "The token the Permit Proxy sends in the " +
							"Authorization header as a Bearer token. Required when " +
							"`auth_mechanism` is `Bearer`.",
					},
					"basic": schema.StringAttribute{
						Optional: true,
						MarkdownDescription: "The `user:password` the Permit Proxy sends in " +
							"the Authorization header as Basic credentials. Required when " +
							"`auth_mechanism` is `Basic`.",
					},
					"headers": schema.MapAttribute{
						Optional:    true,
						ElementType: types.StringType,
						MarkdownDescription: "The headers the Permit Proxy sends to the " +
							"backend service, by header name. Required when `auth_mechanism` " +
							"is `Headers`. A value cannot be null.",
					},
				},
			},
			"mapping_rules": schema.ListNestedAttribute{
				Required: true,
				MarkdownDescription: "Proxy config mapping rules will include the rules that will be used to map the request to the backend service by a URL and a http method. " +
					"The Permit API identifies a rule by its `url` and `http_method`, so no two " +
					"rules may have the same pair. When a rule leaves the list, or its `url` or " +
					"`http_method` changes, the provider removes the old rule from Permit. Each " +
					"create and update leaves Permit with exactly the rules in the list, in the " +
					"list's order: an update also removes the rules added outside Terraform. " +
					"Terraform does not detect rules reordered outside Terraform: the state keeps " +
					"the list's order, and the next update of the proxy config restores it in " +
					"Permit. To group the rules by application, build the list from a map of " +
					"applications with a for expression and `flatten()`, as the example shows: " +
					"the `url` and `http_method` pair must then be unique across all " +
					"applications.",
				Validators: []validator.List{
					uniqueMappingRulesValidator{},
				},
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"url": schema.StringAttribute{
							Required: true,
							MarkdownDescription: "The URL that a request must match, such as " +
								"`https://billing.example.com/v1/invoices`, or a regular " +
								"expression when `url_type` is `regex`. When it creates the " +
								"proxy config, the Permit API adds to `resource` a string " +
								"attribute for each placeholder in the URL that it lacks, such " +
								"as `invoice_id` for `.../invoices/{invoice_id}`. Any text in " +
								"braces counts, `{3}` in a regular expression included. A " +
								"`permitio_resource` that manages that resource then no longer " +
								"matches Permit, and its next plan removes the attribute. An " +
								"update of the proxy config adds no attribute.",
						},
						"url_type": schema.StringAttribute{
							Optional: true,
							MarkdownDescription: "How `url` matches the request URL. Set to " +
								"`regex` to match it as a regular expression; omit it to match " +
								"`url` as a URL. The API checks that `url` is a valid URL, or a " +
								"valid regular expression, only when it creates the proxy " +
								"config: an update stores `url` without checking it.",
							Validators: []validator.String{
								stringvalidator.OneOf(string(models.URLTypeRegex)),
							},
						},
						"http_method": schema.StringAttribute{
							Required: true,
							MarkdownDescription: "The HTTP method that a request must use, " +
								"in lower case: `get`, `post`, `put`, `patch`, `delete`, " +
								"`head` or `options`.",
							Validators: []validator.String{
								stringvalidator.OneOf(httpMethods()...),
							},
						},
						"resource": schema.StringAttribute{
							Required: true,
							MarkdownDescription: "The key of the resource that a matching " +
								"request acts on. When it creates the proxy config, the Permit " +
								"API creates the resource if it doesn't exist, with the rule's " +
								"action and URL placeholder attributes; an update of the proxy " +
								"config creates none. Set it to the `key` of the " +
								"`permitio_resource` that manages the resource, so that " +
								"Terraform creates the resource first: a `permitio_resource` " +
								"created after the proxy config fails, since its key is taken.",
						},
						"action": schema.StringAttribute{
							Optional: true,
							MarkdownDescription: "The key of the action on `resource` that a " +
								"matching request is checked for. Without it, the action is " +
								"`http_method`, such as `get`. When it creates the proxy config, " +
								"the Permit API adds the action to `resource` if it lacks it; an " +
								"update of the proxy config adds none. Declare the action in " +
								"the `permitio_resource` that manages the resource, or that " +
								"resource's next plan removes it.",
							Validators: []validator.String{
								stringvalidator.LengthAtLeast(1),
							},
						},
						"priority": schema.Int64Attribute{
							Optional: true,
							MarkdownDescription: "The priority of the rule when more than one " +
								"rule matches a request: the higher the number, the higher " +
								"the precedence. It is a 32-bit integer, from -2147483648 " +
								"to 2147483647.",
							Validators: []validator.Int64{
								int64validator.Between(math.MinInt32, math.MaxInt32),
							},
						},
						"headers": schema.MapAttribute{
							Optional:    true,
							ElementType: types.StringType,
							MarkdownDescription: "Header values that a request must have to " +
								"match the rule.",
						},
					},
				},
			},
		},
	}
}

func (c *proxyConfigResource) ConfigValidators(context.Context) []resource.ConfigValidator {
	return []resource.ConfigValidator{
		resourcevalidator.Conflicting(
			path.MatchRoot("auth_secret").AtName("basic"),
			path.MatchRoot("auth_secret").AtName("bearer"),
			path.MatchRoot("auth_secret").AtName("headers"),
		),
	}
}

// secretAttributes maps each auth mechanism to the attribute of auth_secret that
// holds its secret.
var secretAttributes = map[models.AuthMechanism]string{
	models.AuthMechanismBearer:  "bearer",
	models.AuthMechanismBasic:   "basic",
	models.AuthMechanismHeaders: "headers",
}

// ValidateConfig checks that auth_mechanism is one the API takes, that auth_secret
// has the secret it names, and that no header of auth_secret.headers is null. It
// reads only those two attributes, and skips each check while a value it needs is
// unknown, as Terraform's validate walk holds a value from a variable or another
// resource.
func (c *proxyConfigResource) ValidateConfig(
	ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse,
) {
	var mechanism types.String
	var secret types.Object
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("auth_mechanism"), &mechanism)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("auth_secret"), &secret)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !mechanism.IsUnknown() && !mechanism.IsNull() &&
		!models.AuthMechanism(mechanism.ValueString()).Known() {
		resp.Diagnostics.AddAttributeError(
			path.Root("auth_mechanism"),
			"Invalid auth_mechanism",
			fmt.Sprintf("auth_mechanism must be Bearer, Basic or Headers, got %s",
				mechanism.ValueString()),
		)
		return
	}
	if secret.IsUnknown() || secret.IsNull() {
		return
	}
	if headers, ok := secret.Attributes()["headers"].(types.Map); ok && !headers.IsUnknown() {
		for _, name := range slices.Sorted(maps.Keys(headers.Elements())) {
			if headers.Elements()[name].IsNull() {
				resp.Diagnostics.AddAttributeError(
					path.Root("auth_secret").AtName("headers").AtMapKey(name),
					"Null header value",
					fmt.Sprintf("auth_secret.headers[%q] is null. Set it to the value the "+
						"Permit Proxy sends in the header, or remove the header.", name),
				)
			}
		}
	}
	if mechanism.IsUnknown() || mechanism.IsNull() {
		return
	}
	field := secretAttributes[models.AuthMechanism(mechanism.ValueString())]
	if value, ok := secret.Attributes()[field]; ok && value.IsNull() {
		resp.Diagnostics.AddError(
			fmt.Sprintf("auth_mechanism was set to `%s` but auth_secret.%s is not set", field, field),
			fmt.Sprintf("Set auth_secret.%s to the secret the Permit Proxy sends, or set "+
				"auth_mechanism to the one the secret is for.", field),
		)
		return
	}
}

func (c *proxyConfigResource) Create(ctx context.Context, request resource.CreateRequest, response *resource.CreateResponse) {
	var (
		model proxyConfigModel
	)

	response.Diagnostics.Append(request.Plan.Get(ctx, &model)...)

	if response.Diagnostics.HasError() {
		return
	}

	created, err := c.client.create(ctx, model)

	if err != nil {
		response.Diagnostics.AddError(
			"Unable to create proxy config",
			common.APIErrorDetail("create", "proxy config", model.Key.ValueString(), err),
		)
		return
	}

	// Set state to fully populated data
	response.Diagnostics.Append(response.State.Set(ctx, created)...)

	if response.Diagnostics.HasError() {
		return
	}
}

func (c *proxyConfigResource) Read(ctx context.Context, request resource.ReadRequest, response *resource.ReadResponse) {
	// Read takes only what it looks the proxy config up by, the order of the
	// mapping rules and the secret, which it keeps when the API masks it. The
	// state of an imported proxy config has only the key.
	var model proxyConfigModel

	response.Diagnostics.Append(request.State.GetAttribute(ctx, path.Root("id"), &model.Id)...)
	response.Diagnostics.Append(request.State.GetAttribute(ctx, path.Root("key"), &model.Key)...)
	response.Diagnostics.Append(request.State.GetAttribute(ctx, path.Root("mapping_rules"),
		&model.MappingRules)...)
	response.Diagnostics.Append(request.State.GetAttribute(ctx, path.Root("auth_secret"),
		&model.AuthSecret)...)

	if response.Diagnostics.HasError() {
		return
	}

	read, masked, err := c.client.read(ctx, model)

	if err != nil {
		if common.IsNotFoundErr(err) {
			response.State.RemoveResource(ctx)
			return
		}
		response.Diagnostics.AddError(
			"Unable to read proxy config",
			common.APIErrorDetail("read", "proxy config", model.Key.ValueString(), err),
		)
		return
	}

	switch {
	case read.AuthSecret == nil && masked:
		response.Diagnostics.AddWarning(
			"The proxy config's secret could not be read",
			fmt.Sprintf("The Permit API returned the secret of proxy config %q masked, as it "+
				"does to an API key that may not update the proxy config, so the state has no "+
				"auth_secret. Set auth_secret in the configuration: the next apply sends it "+
				"to Permit.", read.Key.ValueString()),
		)
	case read.AuthSecret == nil:
		response.Diagnostics.AddWarning(
			"The proxy config has no secret in Permit",
			fmt.Sprintf("The Permit API returned proxy config %q without a secret, so the "+
				"state has no auth_secret. The next apply sends the auth_secret of the "+
				"configuration to Permit.", read.Key.ValueString()),
		)
	}

	// Set state
	response.Diagnostics.Append(response.State.Set(ctx, &read)...)

	if response.Diagnostics.HasError() {
		return
	}
}

func (c *proxyConfigResource) Update(ctx context.Context, request resource.UpdateRequest, response *resource.UpdateResponse) {
	var model proxyConfigModel

	response.Diagnostics.Append(request.Plan.Get(ctx, &model)...)

	if response.Diagnostics.HasError() {
		return
	}

	// The update removes the mapping rules Permit holds now, which can include
	// rules added after the refresh that the plan was made from.
	stored, err := c.client.storedMappingRules(ctx, model)

	if err != nil {
		response.Diagnostics.AddError(
			"Unable to update proxy config",
			common.APIErrorDetail("read", "proxy config", model.Key.ValueString(), err),
		)
		return
	}

	proxyConfig, err := c.client.update(ctx, model, stored)

	if err != nil {
		response.Diagnostics.AddError(
			"Unable to update proxy config",
			common.APIErrorDetail("update", "proxy config", model.Key.ValueString(), err),
		)
		return
	}
	response.Diagnostics.Append(response.State.Set(ctx, proxyConfig)...)
	if response.Diagnostics.HasError() {
		return
	}
}

func (c *proxyConfigResource) Delete(ctx context.Context, request resource.DeleteRequest, response *resource.DeleteResponse) {
	var model proxyConfigModel
	response.Diagnostics.Append(request.State.Get(ctx, &model)...)

	if response.Diagnostics.HasError() {
		return
	}

	err := c.client.delete(ctx, model)

	if err != nil && !common.IsNotFoundErr(err) {
		response.Diagnostics.AddError(
			"Error deleting Proxy Config",
			common.APIErrorDetail("delete", "proxy config", model.Key.ValueString(), err),
		)
		return
	}
}

// ImportState imports a proxy config by its key. Read fills in the mapping rules
// in the order the API holds them, and the secret of any auth mechanism, which the
// API returns only to an API key that may update the proxy config.
func (c *proxyConfigResource) ImportState(
	ctx context.Context, request resource.ImportStateRequest, response *resource.ImportStateResponse,
) {
	common.ImportState(ctx, "key", request, response)
}
