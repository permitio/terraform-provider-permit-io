package email_configurations

import (
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/types"
)

// The email provider types an email configuration can be for, as the API's
// discriminator names them.
const (
	providerTypeSMTP    = "smtp"
	providerTypeMailgun = "mailgun"
)

// emailConfigurationModel is the state of a permitio_email_configuration.
type emailConfigurationModel struct {
	Id                types.String  `tfsdk:"id"`
	OrganizationId    types.String  `tfsdk:"organization_id"`
	ProjectId         types.String  `tfsdk:"project_id"`
	EnvironmentId     types.String  `tfsdk:"environment_id"`
	EmailProviderType types.String  `tfsdk:"email_provider_type"`
	Smtp              *smtpModel    `tfsdk:"smtp"`
	Mailgun           *mailgunModel `tfsdk:"mailgun"`
}

// smtpModel is the smtp block of a permitio_email_configuration.
type smtpModel struct {
	Host        types.String `tfsdk:"host"`
	Port        types.Int64  `tfsdk:"port"`
	Username    types.String `tfsdk:"username"`
	Password    types.String `tfsdk:"password"`
	FromAddress types.String `tfsdk:"from_address"`
}

// mailgunModel is the mailgun block of a permitio_email_configuration.
type mailgunModel struct {
	ApiKey      types.String `tfsdk:"api_key"`
	Domain      types.String `tfsdk:"domain"`
	Region      types.String `tfsdk:"region"`
	FromAddress types.String `tfsdk:"from_address"`
}

// label names the email configuration in diagnostics, by its project and
// environment, which identify it.
func (m emailConfigurationModel) label() string {
	return m.ProjectId.ValueString() + "/" + m.EnvironmentId.ValueString()
}

// smtpBody is the body of an upsert of an SMTP email configuration.
type smtpBody struct {
	EmailProviderType string `json:"email_provider_type"`
	Host              string `json:"host"`
	Port              int64  `json:"port"`
	Username          string `json:"username"`
	Password          string `json:"password"`
	FromAddress       string `json:"from_address"`
}

// mailgunBody is the body of an upsert of a Mailgun email configuration.
type mailgunBody struct {
	EmailProviderType string `json:"email_provider_type"`
	ApiKey            string `json:"api_key"`
	Domain            string `json:"domain"`
	Region            string `json:"region"`
	FromAddress       string `json:"from_address"`
}

// requestBody returns the body of an upsert of plan, for the email provider type
// that plan names: an smtpBody or a mailgunBody. ValidateConfig ensures the block
// the type names is set, so a nil block here is a bug and sends empty fields.
func requestBody(plan emailConfigurationModel) any {
	switch plan.EmailProviderType.ValueString() {
	case providerTypeMailgun:
		mailgun := plan.Mailgun
		if mailgun == nil {
			mailgun = &mailgunModel{}
		}
		return mailgunBody{
			EmailProviderType: providerTypeMailgun,
			ApiKey:            mailgun.ApiKey.ValueString(),
			Domain:            mailgun.Domain.ValueString(),
			Region:            mailgun.Region.ValueString(),
			FromAddress:       mailgun.FromAddress.ValueString(),
		}
	default:
		smtp := plan.Smtp
		if smtp == nil {
			smtp = &smtpModel{}
		}
		return smtpBody{
			EmailProviderType: providerTypeSMTP,
			Host:              smtp.Host.ValueString(),
			Port:              smtp.Port.ValueInt64(),
			Username:          smtp.Username.ValueString(),
			Password:          smtp.Password.ValueString(),
			FromAddress:       smtp.FromAddress.ValueString(),
		}
	}
}

// EmailConfigurationRead is an email configuration as the API returns it, for
// either provider type. It is exported for apicoverage, which decodes the spec's
// responses into it. The API returns the SMTP password and the Mailgun API key
// only masked, never the value set, so those fields are left out: the provider
// ignores the masked value and the state keeps the value of the configuration.
type EmailConfigurationRead struct {
	ID                string `json:"id"`
	OrganizationID    string `json:"organization_id"`
	ProjectID         string `json:"project_id"`
	EnvironmentID     string `json:"environment_id"`
	EmailProviderType string `json:"email_provider_type"`
	// Host, Port and Username are of an SMTP configuration.
	Host     string `json:"host"`
	Port     int64  `json:"port"`
	Username string `json:"username"`
	// Domain and Region are of a Mailgun configuration.
	Domain string `json:"domain"`
	Region string `json:"region"`
	// FromAddress is on both provider types.
	FromAddress string `json:"from_address"`
}

// toModel returns the model of the email configuration the API answered with.
// prior is the plan or the prior state: the model keeps its project_id and
// environment_id, which the configuration may name by key or ID while the API
// returns IDs, and the SMTP password or Mailgun API key, which the API returns
// only masked. It fails when the API returns a provider type the provider does not
// know, which would leave the state without a matching block.
func (r EmailConfigurationRead) toModel(prior emailConfigurationModel) (
	emailConfigurationModel, error,
) {
	model := emailConfigurationModel{
		Id:                types.StringValue(r.ID),
		OrganizationId:    types.StringValue(r.OrganizationID),
		ProjectId:         prior.ProjectId,
		EnvironmentId:     prior.EnvironmentId,
		EmailProviderType: types.StringValue(r.EmailProviderType),
	}
	switch r.EmailProviderType {
	case providerTypeSMTP:
		password := types.StringNull()
		if prior.Smtp != nil {
			password = prior.Smtp.Password
		}
		model.Smtp = &smtpModel{
			Host:        types.StringValue(r.Host),
			Port:        types.Int64Value(r.Port),
			Username:    types.StringValue(r.Username),
			Password:    password,
			FromAddress: types.StringValue(r.FromAddress),
		}
	case providerTypeMailgun:
		apiKey := types.StringNull()
		if prior.Mailgun != nil {
			apiKey = prior.Mailgun.ApiKey
		}
		model.Mailgun = &mailgunModel{
			ApiKey:      apiKey,
			Domain:      types.StringValue(r.Domain),
			Region:      types.StringValue(r.Region),
			FromAddress: types.StringValue(r.FromAddress),
		}
	default:
		return emailConfigurationModel{}, fmt.Errorf("the API returned the email_provider_type "+
			"%q, which is not %q or %q", r.EmailProviderType, providerTypeSMTP, providerTypeMailgun)
	}
	return model, nil
}
