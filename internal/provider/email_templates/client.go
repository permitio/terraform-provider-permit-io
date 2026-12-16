package email_templates

import (
	"context"
	"net/http"

	"github.com/permitio/terraform-provider-permit-io/internal/provider/apiclient"
)

// emailTemplatesClient sends the email template requests the SDK has no call for.
type emailTemplatesClient struct {
	api *apiclient.Client
}

// templateURL returns the URL of the email template of templateType.
func (c *emailTemplatesClient) templateURL(templateType string) string {
	return c.api.FactsURL("email_templates", templateType)
}

// read reads the email template of templateType with get_template_by_type.
func (c *emailTemplatesClient) read(
	ctx context.Context, templateType string,
) (EmailTemplateRead, error) {
	var read EmailTemplateRead
	if err := c.api.Do(ctx, http.MethodGet, c.templateURL(templateType), nil, &read); err != nil {
		return EmailTemplateRead{}, err
	}
	return read, nil
}

// write sets the email template of templateType with update_template_by_type, which
// both Create and Update send.
func (c *emailTemplatesClient) write(
	ctx context.Context, templateType string, body emailTemplateUpdate,
) (EmailTemplateRead, error) {
	var read EmailTemplateRead
	if err := c.api.Do(ctx, http.MethodPost, c.templateURL(templateType), body, &read); err != nil {
		return EmailTemplateRead{}, err
	}
	return read, nil
}
