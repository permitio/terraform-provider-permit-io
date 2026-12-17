// Package email_configurations implements permitio_email_configuration, the email
// provider configuration of one Permit environment: the SMTP or Mailgun server
// that Permit sends email through for that environment, such as the invitations
// and approval requests of its Elements components.
package email_configurations

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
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
	_ resource.Resource                   = &EmailConfigurationResource{}
	_ resource.ResourceWithConfigure      = &EmailConfigurationResource{}
	_ resource.ResourceWithValidateConfig = &EmailConfigurationResource{}
	_ resource.ResourceWithImportState    = &EmailConfigurationResource{}
)

// objectType names an email configuration in diagnostics.
const objectType = "email configuration"

func NewEmailConfigurationResource() resource.Resource {
	return &EmailConfigurationResource{}
}

// EmailConfigurationResource is permitio_email_configuration.
type EmailConfigurationResource struct {
	client emailConfigurationClient
}

// Configure takes the provider's data, which need not have an environment: the
// resource names its project and environment itself, so a project-level or
// organization-level key can manage it.
func (r *EmailConfigurationResource) Configure(ctx context.Context,
	request resource.ConfigureRequest, response *resource.ConfigureResponse,
) {
	data := providerdata.ConfigureWithoutEnvironment(ctx, request, response)
	if data == nil {
		return
	}
	r.client = emailConfigurationClient{api: data.API}
}

func (r *EmailConfigurationResource) Metadata(_ context.Context,
	request resource.MetadataRequest, response *resource.MetadataResponse,
) {
	response.TypeName = request.ProviderTypeName + "_email_configuration"
}

func (r *EmailConfigurationResource) Schema(_ context.Context, _ resource.SchemaRequest,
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
	scope := func(name string) schema.StringAttribute {
		return schema.StringAttribute{
			MarkdownDescription: "The key or ID of the " + name + " the email " +
				"configuration is of. Changing it replaces the configuration, as does " +
				"changing it between the key and the ID of the same " + name + ".",
			Required: true,
			PlanModifiers: []planmodifier.String{
				stringplanmodifier.RequiresReplace(),
			},
			Validators: []validator.String{stringvalidator.LengthAtLeast(1)},
		}
	}
	notEmpty := []validator.String{stringvalidator.LengthAtLeast(1)}
	response.Schema = schema.Schema{
		MarkdownDescription: "Manages the email provider configuration of one Permit " +
			"environment: the SMTP or Mailgun server that Permit sends email through for " +
			"the environment, such as the invitations and approval requests of its " +
			"Elements components. An environment has one email configuration, so this " +
			"resource is one per project and environment.\n\n" +
			"The Permit API has no delete for an email configuration: `terraform destroy`, " +
			"and anything that replaces the resource, removes it from the Terraform state " +
			"only, and the configuration stays in Permit. Its create and update are the " +
			"same API call, an upsert.\n\n" +
			"The SMTP password and the Mailgun API key are sensitive and write-only: Permit " +
			"returns them masked, so the state keeps the value last applied, a change made " +
			"outside Terraform does not show, and an imported configuration has neither " +
			"until the next apply. Each is stored in plain text in the state: take it from " +
			"a variable marked `sensitive = true` rather than writing it in the " +
			"configuration. See [the documentation]" +
			"(https://api.permit.io/v2/redoc#tag/Email-Configurations) for more information.",
		Attributes: map[string]schema.Attribute{
			"id":              computedID("The ID Permit assigns to the email configuration."),
			"organization_id": computedID("The ID of the organization the configuration is in."),
			"project_id":      scope("project"),
			"environment_id":  scope("environment"),
			"email_provider_type": schema.StringAttribute{
				MarkdownDescription: "The email provider the configuration is for: `smtp` " +
					"or `mailgun`. Set the block of the same name. Changing it updates the " +
					"configuration in place.",
				Required: true,
				Validators: []validator.String{
					stringvalidator.OneOf(providerTypeSMTP, providerTypeMailgun),
				},
			},
			"smtp": schema.SingleNestedAttribute{
				MarkdownDescription: "The SMTP server to send email through. Set it when " +
					"`email_provider_type` is `smtp`, and leave it out otherwise.",
				Optional: true,
				Attributes: map[string]schema.Attribute{
					"host": schema.StringAttribute{
						MarkdownDescription: "The host name of the SMTP server.",
						Required:            true,
						Validators:          notEmpty,
					},
					"port": schema.Int64Attribute{
						MarkdownDescription: "The port of the SMTP server, from 1 to 65535.",
						Required:            true,
						Validators: []validator.Int64{
							int64validator.Between(1, 65535),
						},
					},
					"username": schema.StringAttribute{
						MarkdownDescription: "The username to authenticate to the SMTP " +
							"server with.",
						Required:   true,
						Validators: notEmpty,
					},
					"password": schema.StringAttribute{
						MarkdownDescription: "The password to authenticate to the SMTP " +
							"server with. Permit returns it masked, so the state keeps the " +
							"value last applied. It is sensitive and stored in plain text " +
							"in the state.",
						Required:   true,
						Sensitive:  true,
						Validators: notEmpty,
					},
					"from_address": schema.StringAttribute{
						MarkdownDescription: "The email address Permit sends email from.",
						Required:            true,
						Validators:          notEmpty,
					},
				},
			},
			"mailgun": schema.SingleNestedAttribute{
				MarkdownDescription: "The Mailgun account to send email through. Set it " +
					"when `email_provider_type` is `mailgun`, and leave it out otherwise.",
				Optional: true,
				Attributes: map[string]schema.Attribute{
					"api_key": schema.StringAttribute{
						MarkdownDescription: "The Mailgun API key. Permit returns it masked, " +
							"so the state keeps the value last applied. It is sensitive and " +
							"stored in plain text in the state.",
						Required:   true,
						Sensitive:  true,
						Validators: notEmpty,
					},
					"domain": schema.StringAttribute{
						MarkdownDescription: "The Mailgun sending domain.",
						Required:            true,
						Validators:          notEmpty,
					},
					"region": schema.StringAttribute{
						MarkdownDescription: "The Mailgun region, such as `us` or `eu`.",
						Required:            true,
						Validators:          notEmpty,
					},
					"from_address": schema.StringAttribute{
						MarkdownDescription: "The email address Permit sends email from.",
						Required:            true,
						Validators:          notEmpty,
					},
				},
			},
		},
	}
}

// ValidateConfig checks that the block of the email provider type is set and the
// other is not: an SMTP configuration needs smtp and no mailgun, and a Mailgun
// configuration needs mailgun and no smtp. It skips the check while
// email_provider_type is unknown.
func (r *EmailConfigurationResource) ValidateConfig(ctx context.Context,
	request resource.ValidateConfigRequest, response *resource.ValidateConfigResponse,
) {
	var config emailConfigurationModel
	response.Diagnostics.Append(request.Config.Get(ctx, &config)...)
	if response.Diagnostics.HasError() || config.EmailProviderType.IsUnknown() ||
		config.EmailProviderType.IsNull() {
		return
	}
	needed, other := "smtp", "mailgun"
	neededSet, otherSet := config.Smtp != nil, config.Mailgun != nil
	if config.EmailProviderType.ValueString() == providerTypeMailgun {
		needed, other = "mailgun", "smtp"
		neededSet, otherSet = otherSet, neededSet
	}
	if !neededSet {
		response.Diagnostics.AddAttributeError(path.Root(needed), "Missing "+needed,
			"email_provider_type is "+config.EmailProviderType.ValueString()+", so the "+
				needed+" block must be set.")
	}
	if otherSet {
		response.Diagnostics.AddAttributeError(path.Root(other), "Unexpected "+other,
			"email_provider_type is "+config.EmailProviderType.ValueString()+", so the "+
				other+" block must not be set: remove it, or set email_provider_type to "+
				other+".")
	}
}

func (r *EmailConfigurationResource) Create(ctx context.Context, request resource.CreateRequest,
	response *resource.CreateResponse,
) {
	var plan emailConfigurationModel
	response.Diagnostics.Append(request.Plan.Get(ctx, &plan)...)
	if response.Diagnostics.HasError() {
		return
	}
	model, ok := r.upsert(ctx, plan, "create", &response.Diagnostics)
	if !ok {
		return
	}
	response.Diagnostics.Append(response.State.Set(ctx, model)...)
}

func (r *EmailConfigurationResource) Update(ctx context.Context, request resource.UpdateRequest,
	response *resource.UpdateResponse,
) {
	var plan emailConfigurationModel
	response.Diagnostics.Append(request.Plan.Get(ctx, &plan)...)
	if response.Diagnostics.HasError() {
		return
	}
	model, ok := r.upsert(ctx, plan, "update", &response.Diagnostics)
	if !ok {
		return
	}
	response.Diagnostics.Append(response.State.Set(ctx, model)...)
}

// upsert sends the upsert of plan, for the operation "create" or "update", and
// returns the model of the configuration the API answered with, with plan's
// secrets kept. It adds an error to diags and returns false when the request or the
// decoding of its answer fails.
func (r *EmailConfigurationResource) upsert(ctx context.Context, plan emailConfigurationModel,
	operation string, diags *diag.Diagnostics,
) (emailConfigurationModel, bool) {
	read, err := r.client.upsert(ctx, plan.ProjectId.ValueString(),
		plan.EnvironmentId.ValueString(), requestBody(plan))
	if err != nil {
		diags.AddError("Unable to "+operation+" "+objectType,
			common.APIErrorDetail(operation, objectType, plan.label(), err))
		return emailConfigurationModel{}, false
	}
	model, err := read.toModel(plan)
	if err != nil {
		diags.AddError("Unable to read "+objectType,
			common.APIErrorDetail("read", objectType, plan.label(), err))
		return emailConfigurationModel{}, false
	}
	return model, true
}

func (r *EmailConfigurationResource) Read(ctx context.Context, request resource.ReadRequest,
	response *resource.ReadResponse,
) {
	var state emailConfigurationModel
	response.Diagnostics.Append(request.State.Get(ctx, &state)...)
	if response.Diagnostics.HasError() {
		return
	}
	read, err := r.client.read(ctx, state.ProjectId.ValueString(),
		state.EnvironmentId.ValueString())
	if err != nil {
		if common.IsNotFoundErr(err) {
			response.State.RemoveResource(ctx)
			return
		}
		response.Diagnostics.AddError("Unable to read "+objectType,
			common.APIErrorDetail("read", objectType, state.label(), err))
		return
	}
	model, err := read.toModel(state)
	if err != nil {
		response.Diagnostics.AddError("Unable to read "+objectType,
			common.APIErrorDetail("read", objectType, state.label(), err))
		return
	}
	response.Diagnostics.Append(response.State.Set(ctx, model)...)
}

// Delete removes the email configuration from the Terraform state only: the Permit
// API has no delete for one, so Permit keeps the configuration. Returning without
// an error lets the framework remove the resource from the state.
func (r *EmailConfigurationResource) Delete(_ context.Context, _ resource.DeleteRequest,
	_ *resource.DeleteResponse,
) {
}

// ImportState imports an email configuration by its project and environment,
// "project_id:environment_id", each a key or an ID. Read then sets the rest; the
// SMTP password and Mailgun API key, which the API returns masked, stay unset until
// the next apply.
func (r *EmailConfigurationResource) ImportState(ctx context.Context,
	request resource.ImportStateRequest, response *resource.ImportStateResponse,
) {
	common.ImportState(ctx, "project_id:environment_id", request, response)
}
