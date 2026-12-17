package email_configurations

import (
	"context"
	"testing"

	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/apiclient"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/httpclient"
)

// TestClientRequestsReachTheirRoutes checks that each request the client sends
// reaches the mock's route for it.
func TestClientRequestsReachTheirRoutes(t *testing.T) {
	client := func(url string) emailConfigurationClient {
		return emailConfigurationClient{api: apiclient.New(apiclient.Config{
			HTTPClient: httpclient.New("test"), URL: url, Key: mockpermit.APIKey,
			ProjectID: mockpermit.ProjectID, EnvironmentID: mockpermit.EnvironmentID,
		})}
	}
	body := smtpBody{
		EmailProviderType: providerTypeSMTP, Host: "smtp.example.com", Port: 587,
		Username: "mailer", Password: "s3cret-fake", FromAddress: "noreply@example.com",
	}

	mockpermit.CheckHTTPRoutes(t, mockpermit.EmailConfigurations,
		map[string]func(ctx context.Context, url string){
			"email_configurations.upsert (HTTP)": func(ctx context.Context, url string) {
				c := client(url)
				_, _ = c.upsert(ctx, mockpermit.ProjectID, mockpermit.EnvironmentID, body)
			},
			"email_configurations.read (HTTP)": func(ctx context.Context, url string) {
				c := client(url)
				_, _ = c.read(ctx, mockpermit.ProjectID, mockpermit.EnvironmentID)
			},
		})
}
