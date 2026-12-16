package email_templates

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/common"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/providerdata"
)

// Ensure the implementation satisfies the expected interfaces.
var (
	_ datasource.DataSource              = &EmailTemplateDataSource{}
	_ datasource.DataSourceWithConfigure = &EmailTemplateDataSource{}
)

func NewEmailTemplateDataSource() datasource.DataSource {
	return &EmailTemplateDataSource{}
}

type EmailTemplateDataSource struct {
	client emailTemplatesClient
}

func (d *EmailTemplateDataSource) Configure(ctx context.Context,
	request datasource.ConfigureRequest, response *datasource.ConfigureResponse,
) {
	data := providerdata.ConfigureDataSource(ctx, request, response)
	if data == nil {
		return
	}
	d.client = emailTemplatesClient{api: data.API}
}

func (d *EmailTemplateDataSource) Metadata(_ context.Context, request datasource.MetadataRequest,
	response *datasource.MetadataResponse,
) {
	response.TypeName = request.ProviderTypeName + "_email_template"
}

func (d *EmailTemplateDataSource) Schema(_ context.Context, _ datasource.SchemaRequest,
	response *datasource.SchemaResponse,
) {
	response.Schema = schema.Schema{
		MarkdownDescription: "Fetches a Permit.io email template by its template type, in " +
			"the environment the provider manages. See [the " +
			"documentation](https://api.permit.io/v2/redoc#tag/Email-Templates) for more " +
			"information.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "The ID Permit assigns to the email template.",
			},
			"organization_id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "The ID of the organization the template is in.",
			},
			"project_id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "The ID of the project the template is in.",
			},
			"environment_id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "The ID of the environment the template is in.",
			},
			"template_type": schema.StringAttribute{
				Required: true,
				MarkdownDescription: "The template type to fetch: one of `approval_flows`, " +
					"`user_management` or `test_email`.",
				Validators: []validator.String{
					stringvalidator.OneOf(emailTemplateTypes...),
				},
			},
			"from_address": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "The email address the template's email is sent from.",
			},
			"redirect_to": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "The URL the email's action link redirects to.",
			},
			"url_ttl": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "How long the email's action link stays valid, as a string.",
			},
			"subject": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "The subject line of the template's email.",
			},
			"messages": schema.MapAttribute{
				Computed:    true,
				ElementType: types.StringType,
				MarkdownDescription: "The template's messages, as a map from message type " +
					"to its content.",
			},
		},
	}
}

func (d *EmailTemplateDataSource) Read(ctx context.Context, request datasource.ReadRequest,
	response *datasource.ReadResponse,
) {
	var config emailTemplateModel
	response.Diagnostics.Append(request.Config.Get(ctx, &config)...)
	if response.Diagnostics.HasError() {
		return
	}

	read, err := d.client.read(ctx, config.TemplateType.ValueString())
	if err != nil {
		response.Diagnostics.AddError("Unable to read email template",
			common.APIErrorDetail("read", "email template", config.TemplateType.ValueString(), err))
		return
	}

	response.Diagnostics.Append(response.State.Set(ctx, modelFromAPI(read))...)
}
