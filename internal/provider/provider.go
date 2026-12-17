package provider

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-log/tflog"
	permit "github.com/permitio/permit-golang/v2"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/api_keys"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/apiclient"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/common"
	conditionsetrules "github.com/permitio/terraform-provider-permit-io/internal/provider/conditionset_rules"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/conditionsets"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/elements_configs"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/email_configurations"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/email_templates"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/environments"
	group_resource_instance_role_assignments "github.com/permitio/terraform-provider-permit-io/internal/provider/group_resource_instance_role_assignments"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/groups"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/httpclient"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/policy_repos"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/projects"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/providerdata"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/proxy_configs"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/relations"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/relationship_tuples"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/resource_action_groups"
	resource_instance_role_assignments "github.com/permitio/terraform-provider-permit-io/internal/provider/resource_instance_role_assignments"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/resource_instances"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/resources"
	role_assignments "github.com/permitio/terraform-provider-permit-io/internal/provider/role_assignments"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/role_derivations"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/roles"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/tenant_attributes"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/tenants"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/user_attributes"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/users"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

const (
	DefaultApiUrl  = "https://api.permit.io"
	DefaultTimeout = 10 * time.Second
)

// Ensure PermitProvider satisfies various provider interfaces.
var _ provider.Provider = &PermitProvider{}

// PermitProvider defines the provider implementation.
type PermitProvider struct {
	// version is set to the provider version on release, "dev" when the
	// provider is built and ran locally, and "test" when running acceptance
	// testing.
	version string
}

// PermitProviderModel describes the provider data model.
type PermitProviderModel struct {
	ApiUrl      types.String `tfsdk:"api_url"`
	ApiKey      types.String `tfsdk:"api_key"`
	Timeout     types.Int64  `tfsdk:"timeout"`
	Project     types.String `tfsdk:"project"`
	Environment types.String `tfsdk:"environment"`
}

func (p *PermitProvider) Metadata(ctx context.Context, req provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = "permitio"
	resp.Version = p.version
}

func (p *PermitProvider) Schema(ctx context.Context, req provider.SchemaRequest, resp *provider.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages the authorization policy, users, groups and tenants of " +
			"a Permit.io environment: the one an environment-level API key belongs to, or the " +
			"one that `project` and `environment` name. It also manages projects, " +
			"environments, API keys and policy repositories.",
		Attributes: map[string]schema.Attribute{
			"api_url": schema.StringAttribute{
				Optional: true,
				MarkdownDescription: "The base URL of the Permit.io API: an `http` or `https` " +
					"URL with a host, an optional port and nothing after them but an optional " +
					"trailing `/`. With an `http` URL of a host other than `localhost` or a " +
					"loopback address, the provider warns that it sends the API key " +
					"unencrypted. Defaults to `" + DefaultApiUrl + "`. Can also be set with " +
					"the `" + apiURLEnvVar + "` environment variable; a value set here takes " +
					"precedence.",
				Validators: []validator.String{apiURLValidator{}},
			},
			"api_key": schema.StringAttribute{
				Optional:  true,
				Sensitive: true,
				MarkdownDescription: "An API key for the Permit.io API: an environment-level, " +
					"project-level or organization-level key. With an environment-level key, " +
					"the provider manages the key's environment. With a project-level key, it " +
					"manages the environment that `environment` names in the key's project. " +
					"With an organization-level key, it manages the environment that " +
					"`project` and `environment` name. Can also be set with the `" +
					apiKeyEnvVar + "` environment variable; a value set here takes " +
					"precedence. The provider needs a key from one of the two.",
			},
			"timeout": schema.Int64Attribute{
				Optional: true,
				MarkdownDescription: "The time limit, in seconds, for each request to the " +
					"Permit.io API, its retries included. The provider sends a request again " +
					"after a 429 response; after a 502, 503 or 504 response or a connection " +
					"that broke before the response, for GET, HEAD, OPTIONS, PUT and DELETE " +
					"requests; and after a connection that could not be opened, unless the " +
					"host name does not resolve. Before each retry it waits for the " +
					"response's `Retry-After`, or else 1 second, doubled for each later " +
					"retry; a wait is at most 16 seconds, plus up to a quarter more so that " +
					"parallel requests do not retry in step. It starts a retry only when the " +
					"time limit leaves room for the wait and another attempt of at least 1 " +
					"second, and it sends a request at most 6 times. Must be greater than 0. " +
					"Defaults to `10`. Can also be set with the `" + timeoutEnvVar + "` " +
					"environment variable; a value set here takes precedence.",
				Validators: []validator.Int64{int64validator.Between(1, maxTimeoutSeconds)},
			},
			"project": schema.StringAttribute{
				Optional: true,
				MarkdownDescription: "The key or ID of the Permit.io project of the " +
					"environment to manage. With an organization-level API key, `environment` " +
					"needs it. With a project-level or environment-level key, it is optional " +
					"and must name the key's project, or the provider fails. Can also be set " +
					"with the `" +
					projectEnvVar + "` environment variable; a value set here takes " +
					"precedence. Must not be empty.",
				Validators: []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"environment": schema.StringAttribute{
				Optional: true,
				MarkdownDescription: "The key or ID of the Permit.io environment to manage, in " +
					"the project of a project-level API key, or in `project` with an " +
					"organization-level key. With either key, the resource types and data " +
					"sources that work in an environment fail without it; " +
					"`permitio_project`, `permitio_environment`, `permitio_api_key`, " +
					"`permitio_policy_repo` and the `permitio_environment_api_key` data " +
					"source work without it. With an environment-level key, it is " +
					"optional and must name the key's environment, or the provider fails. " +
					"Can also be set with the `" + environmentEnvVar + "` environment " +
					"variable; a value set here takes precedence. Must not be empty.",
				Validators: []validator.String{stringvalidator.LengthAtLeast(1)},
			},
		},
	}
}

// The environment variables that set the API key, API URL, timeout, project and
// environment when the provider block leaves them out.
const (
	apiKeyEnvVar      = "PERMITIO_API_KEY" //nolint:gosec // G101: a variable's name, not a key.
	apiURLEnvVar      = "PERMITIO_API_URL"
	timeoutEnvVar     = "PERMITIO_TIMEOUT"
	projectEnvVar     = "PERMITIO_PROJECT"
	environmentEnvVar = "PERMITIO_ENVIRONMENT"
)

// maxTimeoutSeconds is the largest timeout, in seconds, that fits in a
// time.Duration. A larger one would wrap to a negative Duration, which
// http.Client treats as no time limit.
const maxTimeoutSeconds = math.MaxInt64 / int64(time.Second)

func (p *PermitProvider) Configure(ctx context.Context, req provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	var config PermitProviderModel
	tflog.Info(ctx, "Configuring Permit.io client")

	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)

	if resp.Diagnostics.HasError() {
		return
	}

	for _, setting := range []struct {
		attribute, envVar string
		unknown           bool
	}{
		{"api_url", apiURLEnvVar, config.ApiUrl.IsUnknown()},
		{"api_key", apiKeyEnvVar, config.ApiKey.IsUnknown()},
		{"timeout", timeoutEnvVar, config.Timeout.IsUnknown()},
		{"project", projectEnvVar, config.Project.IsUnknown()},
		{"environment", environmentEnvVar, config.Environment.IsUnknown()},
	} {
		if setting.unknown {
			resp.Diagnostics.AddAttributeError(path.Root(setting.attribute),
				"Unknown Permit.io provider "+setting.attribute,
				"The provider cannot create the Permit.io API client, because "+
					setting.attribute+" depends on a value that is not known yet. Apply the "+
					"source of the value first with -target, set "+setting.attribute+
					" to a known value, or leave "+setting.attribute+" out and set the "+
					setting.envVar+" environment variable.")
		}
	}
	if resp.Diagnostics.HasError() {
		return
	}

	settings, diags := resolveSettings(config)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	// Error descriptions redact this key, those of the project and environment
	// reads below included.
	common.AddRedactedAPIKey(settings.apiKey)

	// An API key put in the API URL's host, the project or the environment by
	// mistake is not logged, as it is not shown in errors.
	ctx = tflog.SetField(ctx, "permitio_api_url",
		common.RedactCredentials(settings.apiURL, settings.apiKey))
	ctx = tflog.SetField(ctx, "permitio_api_key", settings.apiKey)
	ctx = tflog.SetField(ctx, "permitio_timeout", settings.timeout.String())
	ctx = tflog.SetField(ctx, "permitio_project",
		common.RedactCredentials(settings.project.value, settings.apiKey))
	ctx = tflog.SetField(ctx, "permitio_environment",
		common.RedactCredentials(settings.environment.value, settings.apiKey))
	ctx = tflog.MaskFieldValuesWithFieldKeys(ctx, "permitio_api_key")

	tflog.Debug(ctx, "Instantiating Permit.io client")
	// The SDK client and the requests the provider sends itself share this HTTP
	// client, so both go to the same URL with the same key, retries and timeout.
	connection := apiclient.Config{
		HTTPClient: newHTTPClient(settings.timeout, p.version),
		URL:        settings.apiURL,
		Key:        settings.apiKey,
	}
	scope, organizationID, err := resolveAPIKeyScope(ctx, apiclient.New(connection))
	if err != nil {
		resp.Diagnostics.AddError("Unable to read the Permit.io API key scope",
			common.RedactCredentials(
				common.APIErrorDetail("read", "the Permit.io API key scope", "", err),
				settings.apiKey)+"\n\n"+scopeErrorHint(err))
		return
	}
	connection.OrganizationID = organizationID
	target, diags := resolveTarget(ctx, apiclient.New(connection), scope, settings)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	permitClient, err := newPermitClient(settings, connection.HTTPClient, target)
	if err != nil {
		resp.Diagnostics.AddError("Unable to create the Permit.io API client",
			common.RedactCredentials(err.Error(), settings.apiKey))
		return
	}

	// Both clients work in the same project and environment.
	connection.ProjectID = target.GetProject()
	connection.EnvironmentID = target.GetEnvironment()
	data := &providerdata.Data{Client: permitClient, API: apiclient.New(connection)}

	resp.DataSourceData = data
	resp.ResourceData = data

	tflog.Info(ctx, "Permit.io client configured", map[string]any{"success": true})
}

// providerSettings are the API key, API URL and timeout of the provider's client,
// and the project and environment it manages, if set.
type providerSettings struct {
	apiKey      string
	apiURL      string
	timeout     time.Duration
	project     setting
	environment setting
}

// setting is the value of a provider argument that is optional and has no default,
// and where it came from.
type setting struct {
	value string
	// source is the argument's name when the provider block sets it, the
	// environment variable's name when that sets it, and "" when neither does.
	source string
	// attribute is the argument's name, or "" when neither sets it.
	attribute string
}

// resolveSetting returns the value of the argument attribute: from value, its
// value in the provider block, else from the environment variable envVar, else
// none. An empty environment variable counts as unset.
func resolveSetting(value types.String, attribute, envVar string) setting {
	if !value.IsNull() {
		return setting{value: value.ValueString(), source: attribute, attribute: attribute}
	}
	if fromEnv := os.Getenv(envVar); fromEnv != "" {
		return setting{value: fromEnv, source: envVar, attribute: attribute}
	}
	return setting{}
}

// resolveSettings takes each setting from the provider block in config, else from
// its environment variable, else from its default; an empty environment variable
// counts as unset. It checks the environment variables it reads, since the
// schema's validators check only the block, and it reports a missing API key.
// config must have no unknown values.
func resolveSettings(config PermitProviderModel) (providerSettings, diag.Diagnostics) {
	var diags diag.Diagnostics
	settings := providerSettings{
		apiURL:      DefaultApiUrl,
		timeout:     DefaultTimeout,
		project:     resolveSetting(config.Project, "project", projectEnvVar),
		environment: resolveSetting(config.Environment, "environment", environmentEnvVar),
	}

	settings.apiKey = resolveSetting(config.ApiKey, "api_key", apiKeyEnvVar).value
	if settings.apiKey == "" {
		diags.AddAttributeError(path.Root("api_key"), "Missing Permit.io API key",
			"The provider needs a Permit.io API key. Set api_key in the "+
				"provider block, or leave api_key out and set the "+apiKeyEnvVar+
				" environment variable. Neither may be empty.")
	}

	apiURLArg := resolveSetting(config.ApiUrl, "api_url", apiURLEnvVar)
	rawURL, urlSetting := apiURLArg.value, apiURLArg.source
	if urlSetting == "" {
		rawURL, urlSetting = DefaultApiUrl, "api_url"
	}
	apiURL, problem := parseAPIURL(rawURL)
	switch {
	case problem == "" && isPlainHTTPToRemoteHost(apiURL):
		settings.apiURL = apiURL
		summary := "Unencrypted Permit.io API URL"
		detail := fmt.Sprintf("%s is %q, an http URL of a host other than this machine, so "+
			"the provider sends the API key to it unencrypted, where anyone on the network "+
			"path can read it. Use an https URL unless that network is trusted.",
			urlSetting, common.RedactCredentials(rawURL, settings.apiKey))
		if urlSetting == apiURLEnvVar {
			diags.AddWarning(summary, detail)
		} else {
			diags.AddAttributeWarning(path.Root("api_url"), summary, detail)
		}
	case problem == "":
		settings.apiURL = apiURL
	case urlSetting == apiURLEnvVar:
		// An API key put in the wrong variable is not shown.
		diags.AddError("Invalid "+apiURLEnvVar+" environment variable",
			apiURLErrorDetail(apiURLEnvVar, rawURL, settings.apiKey, problem)+
				" It sets api_url when the provider block leaves api_url out.")
	default:
		// The validator rejects such an api_url before Configure runs.
		diags.AddAttributeError(path.Root("api_url"), "Invalid Permit.io API URL",
			apiURLErrorDetail("api_url", rawURL, settings.apiKey, problem))
	}

	if !config.Timeout.IsNull() {
		settings.timeout = time.Duration(config.Timeout.ValueInt64()) * time.Second
	} else if value := os.Getenv(timeoutEnvVar); value != "" {
		seconds, err := strconv.ParseInt(value, 10, 64)
		if err == nil && seconds >= 1 && seconds <= maxTimeoutSeconds {
			settings.timeout = time.Duration(seconds) * time.Second
		} else {
			diags.AddError("Invalid "+timeoutEnvVar+" environment variable",
				fmt.Sprintf("%s is %q, which is not a whole number of seconds from 1 to %d. "+
					"It sets timeout when the provider block leaves timeout out.",
					timeoutEnvVar, value, maxTimeoutSeconds))
		}
	}

	return settings, diags
}

// parseAPIURL returns value as the SDK and the provider's own requests need the API
// URL: its scheme in lower case, "://" and its host, with nothing after the host.
// The SDK takes only a lower-case "https" prefix for https and puts everything after
// "://" in the host of each request, so it cannot use user information, a path, a
// query or a fragment. A trailing "/" is dropped. When value is not an http or https
// URL with a host and nothing else but a trailing "/", parseAPIURL returns instead
// what is wrong with value, as words that follow "which".
func parseAPIURL(value string) (apiURL, problem string) {
	parsed, err := url.Parse(value)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") ||
		parsed.Hostname() == "" {
		return "", "is not an absolute http or https URL such as " + DefaultApiUrl
	}
	const onlySchemeAndHost = ". The provider needs only the scheme and host of the API, " +
		"such as " + DefaultApiUrl + ", with an optional trailing \"/\""
	switch {
	case parsed.User != nil:
		return "", "has user information" + onlySchemeAndHost
	case parsed.Path != "" && parsed.Path != "/":
		return "", "has a path" + onlySchemeAndHost
	case parsed.RawQuery != "" || parsed.ForceQuery:
		return "", "has a query" + onlySchemeAndHost
	case strings.Contains(value, "#"):
		return "", "has a fragment" + onlySchemeAndHost
	}
	// url.Parse read the scheme from the start of value and lowered its case.
	return parsed.Scheme + strings.TrimSuffix(value[len(parsed.Scheme):], "/"), ""
}

// isPlainHTTPToRemoteHost reports whether apiURL, which parseAPIURL returned, is an
// http URL of a host other than localhost or a loopback address. A self-hosted API
// can need such a URL, but the API key goes to it unencrypted.
func isPlainHTTPToRemoteHost(apiURL string) bool {
	parsed, err := url.Parse(apiURL)
	if err != nil || parsed.Scheme != "http" {
		return false
	}
	host := parsed.Hostname()
	if strings.EqualFold(host, "localhost") {
		return false
	}
	ip := net.ParseIP(host)
	return ip == nil || !ip.IsLoopback()
}

// apiURLErrorDetail returns the detail of the error about value, the API URL that
// setting sets, when parseAPIURL finds problem in it. apiKey, and any value that
// starts with permit_key_, is redacted from value.
func apiURLErrorDetail(setting, value, apiKey, problem string) string {
	return fmt.Sprintf("%s is %q, which %s.", setting, common.RedactCredentials(value, apiKey),
		problem)
}

// apiURLValidator rejects an api_url that parseAPIURL does not accept.
type apiURLValidator struct{}

func (apiURLValidator) Description(context.Context) string {
	return "value must be an http or https URL with a host and nothing after the host " +
		"but an optional trailing /"
}

func (v apiURLValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (apiURLValidator) ValidateString(
	_ context.Context, req validator.StringRequest, resp *validator.StringResponse,
) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	value := req.ConfigValue.ValueString()
	if _, problem := parseAPIURL(value); problem != "" {
		// An API key put in api_url by mistake is not shown. The validator does not
		// know the provider's API key, so only values that start with permit_key_
		// are redacted.
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid Permit.io API URL",
			apiURLErrorDetail("api_url", value, "", problem))
	}
}

// newHTTPClient returns the HTTP client that every request to the Permit API goes
// through. It retries rate-limited and failed requests and names this provider
// version in the User-Agent, and timeout bounds each request with its retries.
func newHTTPClient(timeout time.Duration, version string) *http.Client {
	client := httpclient.New(version)
	client.Timeout = timeout
	return client
}

// unusedPDPURL is the PDP URL that newPermitClient gives the SDK. The provider
// never calls a PDP, but the SDK reads PERMIT_PDP_URL when no option gives a URL
// and fails to build a client when that URL is invalid. An option keeps that
// variable, which another program may set, from failing the provider.
const unusedPDPURL = "http://localhost:7766"

// newPermitClient returns the SDK client for the Permit API at settings.apiURL,
// which works in the project and environment of target and sends its requests
// through httpClient. The SDK sends each request once: httpClient retries, and the
// SDK's own retries on top would multiply the attempts. settings.timeout bounds a
// whole call, as it bounds each request of httpClient.
func newPermitClient(
	settings providerSettings, httpClient *http.Client, target *keyScope,
) (*permit.Client, error) {
	options := []permit.Option{
		permit.WithAPIKey(settings.apiKey),
		permit.WithAPIURL(settings.apiURL),
		permit.WithPDPURL(unusedPDPURL),
		permit.WithHTTPClient(httpClient),
		permit.WithTimeout(settings.timeout),
		permit.WithRetry(permit.RetryPolicy{}),
	}
	// An organization-level key without a project has no scope to give: the SDK
	// rejects an empty project, and the calls that need one are not made.
	if target.GetProject() != "" {
		options = append(options, permit.WithScope(target.GetProject(), target.GetEnvironment()))
	}
	return permit.New(options...)
}

// apiKeyScopePath is where the Permit API reports an API key's scope.
const apiKeyScopePath = "/v2/api-key/scope" //nolint:gosec // G101: a URL path, not a key.

// resolveAPIKeyScope asks the Permit API which organization, project and
// environment the API key belongs to, and returns the key's level and the IDs of
// its project and environment, each "" when the key has none, and the ID of its
// organization. The SDK needs the answer for every call, the requests the provider
// sends itself need the project and environment IDs, and the request that creates
// an API key needs the organization ID.
// Asking here fails Configure, before any object is read, with the API's status,
// its message and a hint. Left to ask on its first call, the SDK reports a failure
// without the API's message. An error answer is returned as a common.APIStatusError,
// which holds its body with the credentials redacted, so that APIErrorDetail
// describes it as it describes the errors of the provider's other requests.
func resolveAPIKeyScope(ctx context.Context, api *apiclient.Client) (*keyScope, string, error) {
	var scope struct {
		OrganizationID string `json:"organization_id"`
		ProjectID      string `json:"project_id"`
		EnvironmentID  string `json:"environment_id"`
	}
	if err := api.Do(ctx, http.MethodGet, api.APIKeysURL("scope"), nil, &scope); err != nil {
		return nil, "", fmt.Errorf("GET %s: %w", apiKeyScopePath, err)
	}
	organizationID := scope.OrganizationID
	projectID, environmentID := scope.ProjectID, scope.EnvironmentID
	// A scope with an environment and no project, which the API does not send,
	// counts as organization-level.
	switch {
	case projectID != "" && environmentID != "":
		return &keyScope{APIKeyLevel: environmentAPIKeyLevel, project: projectID,
			environment: environmentID}, organizationID, nil
	case projectID != "":
		return &keyScope{APIKeyLevel: projectAPIKeyLevel, project: projectID},
			organizationID, nil
	default:
		return &keyScope{APIKeyLevel: organizationAPIKeyLevel}, organizationID, nil
	}
}

// scopeErrorHint says what to check when reading the API key scope failed with err.
func scopeErrorHint(err error) string {
	var statusErr *common.APIStatusError
	if errors.As(err, &statusErr) {
		switch code := statusErr.StatusCode(); {
		case code == http.StatusUnauthorized || code == http.StatusForbidden:
			return "The Permit.io API rejected the API key. Check the api_key argument or " +
				"the PERMITIO_API_KEY environment variable."
		// The statuses the provider's HTTP client retries while the timeout leaves
		// time.
		case code == http.StatusTooManyRequests || code == http.StatusBadGateway ||
			code == http.StatusServiceUnavailable || code == http.StatusGatewayTimeout:
			return "The Permit.io API is busy or unavailable. Try again later, or raise " +
				"the timeout argument or the PERMITIO_TIMEOUT environment variable so " +
				"that the provider retries for longer."
		case code >= http.StatusInternalServerError:
			return "The Permit.io API failed to handle the request. Try again later, and " +
				"contact Permit.io support if it keeps failing."
		}
	}
	var netErr net.Error
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &netErr) && netErr.Timeout()) {
		return "The request timed out. Raise the timeout argument or the PERMITIO_TIMEOUT " +
			"environment variable, or check that the API at the api_url argument or the " +
			"PERMITIO_API_URL environment variable answers from here."
	}
	return "Check the api_url argument or the PERMITIO_API_URL environment variable, " +
		"and the api_key argument or the PERMITIO_API_KEY environment variable."
}

func (p *PermitProvider) Resources(_ context.Context) []func() resource.Resource {
	return []func() resource.Resource{
		resources.NewResourceResource,
		roles.NewRoleResource,
		conditionsets.NewUserSetResource,
		conditionsets.NewResourceSetResource,
		conditionsetrules.NewConditionSetRuleResource,
		proxy_configs.NewProxyConfigResource,
		relations.NewRelationResource,
		role_derivations.NewRoleDerivationResource,
		tenants.NewTenantResource,
		user_attributes.NewUserAttributeResource,
		tenant_attributes.NewTenantAttributeResource,
		role_assignments.NewRoleAssignmentResource,
		resource_instances.NewResourceInstanceResource,
		resource_instance_role_assignments.NewResourceInstanceRoleAssignmentResource,
		group_resource_instance_role_assignments.NewGroupResourceInstanceRoleAssignmentResource,
		resource_action_groups.NewActionGroupResource,
		users.NewUserResource,
		relationship_tuples.NewTupleResource,
		groups.NewGroupResource,
		role_derivations.NewRoleDerivationConditionsResource,
		elements_configs.NewElementsConfigResource,
		email_templates.NewEmailTemplateResource,
		environments.NewEnvironmentResource,
		groups.NewMemberResource,
		groups.NewNestingResource,
		projects.NewProjectResource,
		api_keys.NewAPIKeyResource,
		policy_repos.NewPolicyRepoResource,
		email_configurations.NewEmailConfigurationResource,
	}
}

func (p *PermitProvider) DataSources(_ context.Context) []func() datasource.DataSource {
	return []func() datasource.DataSource{
		resources.NewResourceDataSource,
		roles.NewRoleDataSource,
		conditionsets.NewConditionSetDataSource,
		users.NewUserDataSource,
		user_attributes.NewUserAttributeDataSource,
		tenant_attributes.NewTenantAttributeDataSource,
		api_keys.NewEnvironmentKeyDataSource,
		email_templates.NewEmailTemplateDataSource,
	}
}

func New(version string) func() provider.Provider {
	return func() provider.Provider {
		return &PermitProvider{
			version: version,
		}
	}
}
