package api_keys

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/common"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/providerdata"
)

var (
	_ datasource.DataSource              = &EnvironmentKeyDataSource{}
	_ datasource.DataSourceWithConfigure = &EnvironmentKeyDataSource{}
)

// environmentKeyObjectType names an environment's API key in diagnostics.
const environmentKeyObjectType = "environment API key"

func NewEnvironmentKeyDataSource() datasource.DataSource {
	return &EnvironmentKeyDataSource{}
}

// EnvironmentKeyDataSource is data.permitio_environment_api_key.
type EnvironmentKeyDataSource struct {
	client apiKeyClient
}

// Configure takes the provider's data, which need not have an environment: the
// data source names the environment it reads the key of.
func (d *EnvironmentKeyDataSource) Configure(ctx context.Context,
	request datasource.ConfigureRequest, response *datasource.ConfigureResponse,
) {
	data := providerdata.ConfigureDataSourceWithoutEnvironment(ctx, request, response)
	if data == nil {
		return
	}
	d.client = apiKeyClient{api: data.API}
}

func (d *EnvironmentKeyDataSource) Metadata(_ context.Context,
	request datasource.MetadataRequest, response *datasource.MetadataResponse,
) {
	response.TypeName = request.ProviderTypeName + "_environment_api_key"
}

func (d *EnvironmentKeyDataSource) Schema(_ context.Context, _ datasource.SchemaRequest,
	response *datasource.SchemaResponse,
) {
	notEmpty := []validator.String{stringvalidator.LengthAtLeast(1)}
	response.Schema = schema.Schema{
		MarkdownDescription: "Reads the API key that Permit makes for each environment, " +
			"which the environment's PDPs use, such as to deploy a PDP for an " +
			"environment that the configuration creates. The key's secret is stored in " +
			"plain text in the Terraform state: keep the state where only those who " +
			"may use the key can read it. The provider's API key must cover the " +
			"environment: a key of its organization, of its project or of the " +
			"environment itself. See [the documentation](https://api.permit.io/v2/" +
			"redoc#tag/API-Keys) for more information.",
		Attributes: map[string]schema.Attribute{
			"project": schema.StringAttribute{
				MarkdownDescription: "The key or ID of the environment's project. " +
					"Defaults to the provider's project: the project of its API key, or " +
					"the one its `project` argument names. With an organization-level " +
					"API key and no `project` in the provider, it is required. Must not " +
					"be empty.",
				Optional:   true,
				Validators: notEmpty,
			},
			"environment": schema.StringAttribute{
				MarkdownDescription: "The key or ID of the environment, such as " +
					"`permitio_environment.staging.key`. Must not be empty.",
				Required:   true,
				Validators: notEmpty,
			},
			"id": schema.StringAttribute{
				MarkdownDescription: "The ID of the environment's API key.",
				Computed:            true,
			},
			"secret": schema.StringAttribute{
				MarkdownDescription: "The secret of the environment's API key, which a " +
					"PDP of the environment sends to authenticate. It is stored in plain " +
					"text in the state.",
				Computed:  true,
				Sensitive: true,
			},
		},
	}
}

// Read reads the API key of the environment, in the project that the data source
// names or else in the provider's project.
func (d *EnvironmentKeyDataSource) Read(ctx context.Context, request datasource.ReadRequest,
	response *datasource.ReadResponse,
) {
	var config environmentKeyModel
	response.Diagnostics.Append(request.Config.Get(ctx, &config)...)
	if response.Diagnostics.HasError() {
		return
	}

	project, environment := config.Project.ValueString(), config.Environment.ValueString()
	if config.Project.IsNull() {
		project = d.client.api.ProjectID()
	}
	if project == "" {
		response.Diagnostics.AddAttributeError(path.Root("project"),
			"Missing Permit.io project",
			"The environment's project is needed, but the data source has no project and "+
				"the provider has none: the provider's API key is an organization-level "+
				"key, and neither the provider's project argument nor the PERMITIO_PROJECT "+
				"environment variable is set. Set project in the data source or in the "+
				"provider to the key or ID of the project.")
		return
	}

	// The key's read resolves an environment named by key through a cache that a
	// delete does not clear, so it would answer 404 for an hour for a new
	// environment with a deleted one's key; the environment's own read does not.
	scope, err := d.client.readEnvironment(ctx, project, environment)
	if err != nil {
		response.Diagnostics.AddError("Unable to read "+environmentKeyObjectType,
			common.APIErrorDetail("read", environmentKeyObjectType, project+":"+environment,
				err))
		return
	}

	read, err := d.client.readEnvironmentKey(ctx, project, scope.ID)
	if err != nil {
		response.Diagnostics.AddError("Unable to read "+environmentKeyObjectType,
			common.APIErrorDetail("read", environmentKeyObjectType, project+":"+environment,
				err))
		return
	}

	config.Id = types.StringValue(read.ID)
	config.Secret = types.StringPointerValue(read.Secret)
	response.Diagnostics.Append(response.State.Set(ctx, config)...)
}
