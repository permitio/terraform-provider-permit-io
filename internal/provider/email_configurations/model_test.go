package email_configurations

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
)

// smtpPlan is a plan for an SMTP configuration of the mock's project and
// environment, with the secret in password.
func smtpPlan() emailConfigurationModel {
	return emailConfigurationModel{
		ProjectId:         types.StringValue("proj"),
		EnvironmentId:     types.StringValue("env"),
		EmailProviderType: types.StringValue(providerTypeSMTP),
		Smtp: &smtpModel{
			Host:        types.StringValue("smtp.example.com"),
			Port:        types.Int64Value(587),
			Username:    types.StringValue("mailer"),
			Password:    types.StringValue("s3cret-fake"),
			FromAddress: types.StringValue("noreply@example.com"),
		},
	}
}

// mailgunPlan is a plan for a Mailgun configuration of the mock's project and
// environment, with the secret in api_key.
func mailgunPlan() emailConfigurationModel {
	return emailConfigurationModel{
		ProjectId:         types.StringValue("proj"),
		EnvironmentId:     types.StringValue("env"),
		EmailProviderType: types.StringValue(providerTypeMailgun),
		Mailgun: &mailgunModel{
			ApiKey:      types.StringValue("key-fake"),
			Domain:      types.StringValue("mg.example.com"),
			Region:      types.StringValue("eu"),
			FromAddress: types.StringValue("noreply@example.com"),
		},
	}
}

// TestRequestBody checks that the body is the one of the plan's provider type, with
// the plan's fields, and that a block the plan leaves out sends empty fields rather
// than panicking.
func TestRequestBody(t *testing.T) {
	smtp, ok := requestBody(smtpPlan()).(smtpBody)
	if !ok {
		t.Fatalf("requestBody() of an SMTP plan = %T, want smtpBody", requestBody(smtpPlan()))
	}
	want := smtpBody{
		EmailProviderType: providerTypeSMTP, Host: "smtp.example.com", Port: 587,
		Username: "mailer", Password: "s3cret-fake", FromAddress: "noreply@example.com",
	}
	if smtp != want {
		t.Errorf("requestBody() = %+v, want %+v", smtp, want)
	}

	mailgun, ok := requestBody(mailgunPlan()).(mailgunBody)
	if !ok {
		t.Fatalf("requestBody() of a Mailgun plan = %T, want mailgunBody",
			requestBody(mailgunPlan()))
	}
	wantMailgun := mailgunBody{
		EmailProviderType: providerTypeMailgun, ApiKey: "key-fake", Domain: "mg.example.com",
		Region: "eu", FromAddress: "noreply@example.com",
	}
	if mailgun != wantMailgun {
		t.Errorf("requestBody() = %+v, want %+v", mailgun, wantMailgun)
	}

	noBlock := requestBody(emailConfigurationModel{
		EmailProviderType: types.StringValue(providerTypeSMTP),
	})
	if body, ok := noBlock.(smtpBody); !ok || body.Host != "" || body.Port != 0 {
		t.Errorf("requestBody() without an smtp block = %#v, want an empty smtpBody", noBlock)
	}
}

// TestToModelKeepsSecretsAndScope checks that the model keeps the project and
// environment of the prior value, which the configuration may name by key while the
// API returns IDs, and the SMTP password or Mailgun API key, which the API never
// returns, while taking every other field from the API's answer.
func TestToModelKeepsSecretsAndScope(t *testing.T) {
	smtpRead := EmailConfigurationRead{
		ID: "cfg-id", OrganizationID: "org-id", ProjectID: "proj-id", EnvironmentID: "env-id",
		EmailProviderType: providerTypeSMTP, Host: "smtp.example.com", Port: 587,
		Username: "mailer", FromAddress: "noreply@example.com",
	}
	model, err := smtpRead.toModel(smtpPlan())
	if err != nil {
		t.Fatalf("toModel() error = %v", err)
	}
	if got := model.ProjectId.ValueString(); got != "proj" {
		t.Errorf("project_id = %q, want the prior %q", got, "proj")
	}
	if got := model.EnvironmentId.ValueString(); got != "env" {
		t.Errorf("environment_id = %q, want the prior %q", got, "env")
	}
	if got := model.Id.ValueString(); got != "cfg-id" {
		t.Errorf("id = %q, want the API's %q", got, "cfg-id")
	}
	if model.Smtp == nil || model.Smtp.Password.ValueString() != "s3cret-fake" {
		t.Errorf("smtp password = %v, want the prior secret kept", model.Smtp)
	}
	if model.Smtp.Host.ValueString() != "smtp.example.com" || model.Mailgun != nil {
		t.Errorf("toModel() SMTP = %+v, want host from the API and no mailgun block", model.Smtp)
	}

	mailgunRead := EmailConfigurationRead{
		ID: "cfg-id", OrganizationID: "org-id", ProjectID: "proj-id", EnvironmentID: "env-id",
		EmailProviderType: providerTypeMailgun, Domain: "mg.example.com", Region: "eu",
		FromAddress: "noreply@example.com",
	}
	model, err = mailgunRead.toModel(mailgunPlan())
	if err != nil {
		t.Fatalf("toModel() error = %v", err)
	}
	if model.Mailgun == nil || model.Mailgun.ApiKey.ValueString() != "key-fake" {
		t.Errorf("mailgun api_key = %v, want the prior secret kept", model.Mailgun)
	}
	if model.Smtp != nil {
		t.Errorf("toModel() Mailgun kept an smtp block = %+v", model.Smtp)
	}
}

// TestToModelWithoutPriorSecret checks that an answer read against a prior value
// without a matching block, as an import leaves, holds a null secret.
func TestToModelWithoutPriorSecret(t *testing.T) {
	smtpRead := EmailConfigurationRead{
		EmailProviderType: providerTypeSMTP, Host: "smtp.example.com", Port: 25,
		Username: "mailer", FromAddress: "noreply@example.com",
	}
	model, err := smtpRead.toModel(emailConfigurationModel{
		ProjectId: types.StringValue("proj"), EnvironmentId: types.StringValue("env"),
	})
	if err != nil {
		t.Fatalf("toModel() error = %v", err)
	}
	if model.Smtp == nil || !model.Smtp.Password.IsNull() {
		t.Errorf("smtp password = %v, want null when the prior value has no smtp block",
			model.Smtp)
	}

	mailgunRead := EmailConfigurationRead{
		EmailProviderType: providerTypeMailgun, Domain: "mg.example.com", Region: "us",
		FromAddress: "noreply@example.com",
	}
	model, err = mailgunRead.toModel(emailConfigurationModel{
		ProjectId: types.StringValue("proj"), EnvironmentId: types.StringValue("env"),
	})
	if err != nil {
		t.Fatalf("toModel() error = %v", err)
	}
	if model.Mailgun == nil || !model.Mailgun.ApiKey.IsNull() {
		t.Errorf("mailgun api_key = %v, want null when the prior value has no mailgun block",
			model.Mailgun)
	}
}

// TestToModelRejectsUnknownProviderType checks that an answer with a provider type
// the provider does not know fails, rather than leaving the state without a block.
func TestToModelRejectsUnknownProviderType(t *testing.T) {
	read := EmailConfigurationRead{EmailProviderType: "sendgrid"}
	if _, err := read.toModel(smtpPlan()); err == nil {
		t.Error("toModel() with an unknown provider type succeeded, want an error")
	}
}
