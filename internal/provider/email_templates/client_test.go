package email_templates

import (
	"context"
	"testing"

	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/apiclient"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/httpclient"
)

// TestClientRequestsReachTheirRoutes checks that each request the email template
// client builds reaches the mock's route for it.
func TestClientRequestsReachTheirRoutes(t *testing.T) {
	client := func(url string) emailTemplatesClient {
		return emailTemplatesClient{api: apiclient.New(apiclient.Config{
			HTTPClient: httpclient.New("test"), URL: url, Key: mockpermit.APIKey,
			ProjectID: mockpermit.ProjectID, EnvironmentID: mockpermit.EnvironmentID,
		})}
	}

	mockpermit.CheckHTTPRoutes(t, mockpermit.EmailTemplates,
		map[string]func(ctx context.Context, url string){
			"email_templates.read (HTTP)": func(ctx context.Context, url string) {
				c := client(url)
				_, _ = c.read(ctx, "user_management")
			},
			"email_templates.write (HTTP)": func(ctx context.Context, url string) {
				c := client(url)
				_, _ = c.write(ctx, "user_management", emailTemplateUpdate{})
			},
		})
}
