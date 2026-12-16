package email_templates

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// emailTemplateTypes are the template types the API defines; one is the key of a
// permitio_email_template.
var emailTemplateTypes = []string{"approval_flows", "user_management", "test_email"}

// emailMessageKeys are the message types the API defines; they are the keys of the
// messages map.
var emailMessageKeys = []string{
	"approval_flows_deny",
	"approval_flows_approve",
	"approval_flows_request",
	"user_management_invite",
	"test_email",
}

// emailTemplateModel is the Terraform state of a permitio_email_template.
type emailTemplateModel struct {
	Id             types.String `tfsdk:"id"`
	OrganizationId types.String `tfsdk:"organization_id"`
	ProjectId      types.String `tfsdk:"project_id"`
	EnvironmentId  types.String `tfsdk:"environment_id"`
	TemplateType   types.String `tfsdk:"template_type"`
	FromAddress    types.String `tfsdk:"from_address"`
	RedirectTo     types.String `tfsdk:"redirect_to"`
	UrlTtl         types.String `tfsdk:"url_ttl"`
	Subject        types.String `tfsdk:"subject"`
	Messages       types.Map    `tfsdk:"messages"`
}

// emailTemplateMessage is one item of the messages array the API takes and returns:
// a message type and its content.
type emailTemplateMessage struct {
	MessageType    string `json:"message_type"`
	MessageContent string `json:"message_content"`
}

// EmailTemplateRead is an email template as the API returns it to the get and the
// update the provider sends. It is exported for apicoverage, which decodes the
// spec's responses of those operations into it.
type EmailTemplateRead struct {
	TemplateType   string                 `json:"template_type"`
	ID             string                 `json:"id"`
	OrganizationID string                 `json:"organization_id"`
	ProjectID      string                 `json:"project_id"`
	EnvironmentID  string                 `json:"environment_id"`
	FromAddress    string                 `json:"from_address"`
	RedirectTo     string                 `json:"redirect_to"`
	UrlTtl         string                 `json:"url_ttl"`
	Subject        string                 `json:"subject"`
	Messages       []emailTemplateMessage `json:"messages"`
}

// emailTemplateUpdate is the body of update_template_by_type, which both Create and
// Update send. Every field is required.
type emailTemplateUpdate struct {
	FromAddress string                 `json:"from_address"`
	RedirectTo  string                 `json:"redirect_to"`
	UrlTtl      string                 `json:"url_ttl"`
	Subject     string                 `json:"subject"`
	Messages    []emailTemplateMessage `json:"messages"`
}

// toUpdate returns the update body for the plan. It reads the messages map into the
// array the API takes; their order does not matter, since Read reads them back into
// a map.
func (model emailTemplateModel) toUpdate(ctx context.Context) (emailTemplateUpdate, diag.Diagnostics) {
	var messages map[string]string
	diags := model.Messages.ElementsAs(ctx, &messages, false)
	if diags.HasError() {
		return emailTemplateUpdate{}, diags
	}
	body := emailTemplateUpdate{
		FromAddress: model.FromAddress.ValueString(),
		RedirectTo:  model.RedirectTo.ValueString(),
		UrlTtl:      model.UrlTtl.ValueString(),
		Subject:     model.Subject.ValueString(),
		Messages:    make([]emailTemplateMessage, 0, len(messages)),
	}
	for messageType, content := range messages {
		body.Messages = append(body.Messages, emailTemplateMessage{
			MessageType:    messageType,
			MessageContent: content,
		})
	}
	return body, diags
}

// modelFromAPI returns the Terraform state of the email template the API returned.
// It reads the messages array into a map keyed by message type, so the state does
// not depend on the order the API returns them in.
func modelFromAPI(read EmailTemplateRead) emailTemplateModel {
	messages := make(map[string]attr.Value, len(read.Messages))
	for _, message := range read.Messages {
		messages[message.MessageType] = types.StringValue(message.MessageContent)
	}
	return emailTemplateModel{
		Id:             types.StringValue(read.ID),
		OrganizationId: types.StringValue(read.OrganizationID),
		ProjectId:      types.StringValue(read.ProjectID),
		EnvironmentId:  types.StringValue(read.EnvironmentID),
		TemplateType:   types.StringValue(read.TemplateType),
		FromAddress:    types.StringValue(read.FromAddress),
		RedirectTo:     types.StringValue(read.RedirectTo),
		UrlTtl:         types.StringValue(read.UrlTtl),
		Subject:        types.StringValue(read.Subject),
		Messages:       types.MapValueMust(types.StringType, messages),
	}
}
