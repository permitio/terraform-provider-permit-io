package email_configurations

import (
	"context"
	"net/http"

	"github.com/permitio/terraform-provider-permit-io/internal/provider/apiclient"
)

// emailConfigurationClient sends the email configuration requests through
// apiclient: the SDK has no call for them, and the requests work in the project
// and environment the resource's own arguments name, not the provider's own.
type emailConfigurationClient struct {
	api *apiclient.Client
}

// configURL returns the URL of the email configuration of the environment named
// environment in the project named project, each by key or ID.
func (c *emailConfigurationClient) configURL(project, environment string) string {
	return c.api.EnvironmentFactsURL(project, environment, "email_configurations")
}

// upsert creates or updates the email configuration of the environment named
// environment in the project named project, each by key or ID, with body, and
// returns it as the API returned it. The API's POST is an upsert, so Create and
// Update both send it.
func (c *emailConfigurationClient) upsert(ctx context.Context, project, environment string,
	body any,
) (EmailConfigurationRead, error) {
	var read EmailConfigurationRead
	err := c.api.Do(ctx, http.MethodPost, c.configURL(project, environment), body, &read)
	return read, err
}

// read returns the email configuration of the environment named environment in the
// project named project, each by key or ID. The API answers 404 when the
// environment has none.
func (c *emailConfigurationClient) read(ctx context.Context, project, environment string) (
	EmailConfigurationRead, error,
) {
	var read EmailConfigurationRead
	err := c.api.Do(ctx, http.MethodGet, c.configURL(project, environment), nil, &read)
	return read, err
}
