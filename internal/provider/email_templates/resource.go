package email_templates

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/mapvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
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
	_ resource.Resource                = &EmailTemplateResource{}
	_ resource.ResourceWithConfigure   = &EmailTemplateResource{}
	_ resource.ResourceWithImportState = &EmailTemplateResource{}
)

func NewEmailTemplateResource() resource.Resource {
	return &EmailTemplateResource{}
}

type EmailTemplateResource struct {
	client emailTemplatesClient
}

func (r *EmailTemplateResource) Metadata(_ context.Context, request resource.MetadataRequest,
	response *resource.MetadataResponse,
) {
	response.TypeName = request.ProviderTypeName + "_email_template"
}

func (r *EmailTemplateResource) Configure(ctx context.Context, request resource.ConfigureRequest,
	response *resource.ConfigureResponse,
) {
	data := providerdata.Configure(ctx, request, response)
	if data == nil {
		return
	}
	r.client = emailTemplatesClient{api: data.API}
}

func (r *EmailTemplateResource) Schema(_ context.Context, _ resource.SchemaRequest,
	response *resource.SchemaResponse,
) {
	response.Schema = schema.Schema{
		MarkdownDescription: "A Permit.io email template: the email Permit sends for one " +
			"template type in the environment the provider manages. The API has no create " +
			"or delete for a template, only a read and an update. Applying this resource " +
			"updates the template's fields; destroying it removes the template from " +
			"Terraform state only and leaves it in Permit unchanged. See [the " +
			"documentation](https://api.permit.io/v2/redoc#tag/Email-Templates) for more " +
			"information.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "The ID Permit assigns to the email template.",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseNonNullStateForUnknown(),
				},
			},
			"organization_id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "The ID of the organization the template is in.",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseNonNullStateForUnknown(),
				},
			},
			"project_id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "The ID of the project the template is in.",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseNonNullStateForUnknown(),
				},
			},
			"environment_id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "The ID of the environment the template is in.",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseNonNullStateForUnknown(),
				},
			},
			"template_type": schema.StringAttribute{
				Required: true,
				MarkdownDescription: "The template type, which identifies the template in " +
					"the environment: one of `approval_flows`, `user_management` or " +
					"`test_email`. Changing it replaces the resource.",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
				Validators: []validator.String{
					stringvalidator.OneOf(emailTemplateTypes...),
				},
			},
			"from_address": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "The email address the template's email is sent from.",
			},
			"redirect_to": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "The URL the email's action link redirects to.",
			},
			"url_ttl": schema.StringAttribute{
				Required: true,
				MarkdownDescription: "How long the email's action link stays valid, as a " +
					"string the API accepts.",
			},
			"subject": schema.StringAttribute{
				Required: true,
				MarkdownDescription: "The subject line of the template's email. Permit " +
					"escapes HTML characters in it, such as `&` as `&amp;`, so write it " +
					"as Permit stores it, or the apply fails.",
			},
			"messages": schema.MapAttribute{
				Required:    true,
				ElementType: types.StringType,
				MarkdownDescription: "The template's messages, as a map from message type " +
					"to its content. Each key is one of `approval_flows_deny`, " +
					"`approval_flows_approve`, `approval_flows_request`, " +
					"`user_management_invite` or `test_email`; which keys a template needs " +
					"depends on its `template_type`. Permit sanitizes the HTML of a " +
					"message when it stores it: it removes the `html`, `head` and `body` " +
					"tags and any unsafe markup, so write the message as Permit stores " +
					"it, or the apply fails and names what Permit changed.",
				Validators: []validator.Map{
					mapvalidator.KeysAre(stringvalidator.OneOf(emailMessageKeys...)),
				},
			},
		},
	}
}

func (r *EmailTemplateResource) Create(ctx context.Context, request resource.CreateRequest,
	response *resource.CreateResponse,
) {
	var plan emailTemplateModel
	response.Diagnostics.Append(request.Plan.Get(ctx, &plan)...)
	if response.Diagnostics.HasError() {
		return
	}

	body, diags := plan.toUpdate(ctx)
	response.Diagnostics.Append(diags...)
	if response.Diagnostics.HasError() {
		return
	}

	read, err := r.client.write(ctx, plan.TemplateType.ValueString(), body)
	if err != nil {
		response.Diagnostics.AddError("Failed creating email template",
			common.APIErrorDetail("create", "email template", plan.TemplateType.ValueString(), err))
		return
	}

	stored := modelFromAPI(read)
	response.Diagnostics.Append(checkStoredAsGiven(ctx, plan, stored)...)
	if response.Diagnostics.HasError() {
		return
	}
	response.Diagnostics.Append(response.State.Set(ctx, stored)...)
}

func (r *EmailTemplateResource) Read(ctx context.Context, request resource.ReadRequest,
	response *resource.ReadResponse,
) {
	var state emailTemplateModel
	response.Diagnostics.Append(request.State.Get(ctx, &state)...)
	if response.Diagnostics.HasError() {
		return
	}

	read, err := r.client.read(ctx, state.TemplateType.ValueString())
	if err != nil {
		if common.IsNotFoundErr(err) {
			response.State.RemoveResource(ctx)
			return
		}
		response.Diagnostics.AddError("Failed reading email template",
			common.APIErrorDetail("read", "email template", state.TemplateType.ValueString(), err))
		return
	}

	response.Diagnostics.Append(response.State.Set(ctx, modelFromAPI(read))...)
}

func (r *EmailTemplateResource) Update(ctx context.Context, request resource.UpdateRequest,
	response *resource.UpdateResponse,
) {
	var plan emailTemplateModel
	response.Diagnostics.Append(request.Plan.Get(ctx, &plan)...)
	if response.Diagnostics.HasError() {
		return
	}

	body, diags := plan.toUpdate(ctx)
	response.Diagnostics.Append(diags...)
	if response.Diagnostics.HasError() {
		return
	}

	read, err := r.client.write(ctx, plan.TemplateType.ValueString(), body)
	if err != nil {
		response.Diagnostics.AddError("Failed updating email template",
			common.APIErrorDetail("update", "email template", plan.TemplateType.ValueString(), err))
		return
	}

	stored := modelFromAPI(read)
	response.Diagnostics.Append(checkStoredAsGiven(ctx, plan, stored)...)
	if response.Diagnostics.HasError() {
		return
	}
	response.Diagnostics.Append(response.State.Set(ctx, stored)...)
}

// Delete removes the email template from Terraform state only: the API has no delete
// for an email template, so the template stays in Permit unchanged.
func (r *EmailTemplateResource) Delete(_ context.Context, _ resource.DeleteRequest,
	_ *resource.DeleteResponse,
) {
}

// ImportState imports an email template by its template type. The project and
// environment are those the provider is configured for, as for every
// environment-scoped resource.
func (r *EmailTemplateResource) ImportState(ctx context.Context,
	request resource.ImportStateRequest, response *resource.ImportStateResponse,
) {
	common.ImportState(ctx, "template_type", request, response)
}
