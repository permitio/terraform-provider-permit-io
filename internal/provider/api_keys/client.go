package api_keys

import (
	"context"
	"net/http"

	"github.com/permitio/terraform-provider-permit-io/internal/provider/apiclient"
)

// apiKeyClient sends the API key requests through apiclient: the SDK reads a null
// string and an empty one alike, and does not keep the text of a timestamp. The create
// names the organization, project and environment by ID, which it reads from a key or
// an ID; every other request takes a key or an ID.
type apiKeyClient struct {
	api *apiclient.Client
}

// create creates the API key in body and returns it as the API returned it, with
// its secret.
func (c *apiKeyClient) create(ctx context.Context, body apiKeyCreate) (APIKeyRead, error) {
	var created APIKeyRead
	err := c.api.Do(ctx, http.MethodPost, c.api.APIKeysURL(), body, &created)
	return created, err
}

// read returns the API key with ID id, with its secret.
func (c *apiKeyClient) read(ctx context.Context, id string) (APIKeyRead, error) {
	var read APIKeyRead
	err := c.api.Do(ctx, http.MethodGet, c.api.APIKeysURL(id), nil, &read)
	return read, err
}

// delete deletes the API key with ID id.
func (c *apiKeyClient) delete(ctx context.Context, id string) error {
	return c.api.Do(ctx, http.MethodDelete, c.api.APIKeysURL(id), nil, nil)
}

// readProject reads the project named project, by key or ID.
func (c *apiKeyClient) readProject(ctx context.Context, project string) (ScopeObject, error) {
	var read ScopeObject
	err := c.api.Do(ctx, http.MethodGet, c.api.ProjectsURL(project), nil, &read)
	return read, err
}

// readEnvironment reads the environment named environment in the project named
// project, each by key or ID.
func (c *apiKeyClient) readEnvironment(ctx context.Context, project, environment string) (
	ScopeObject, error,
) {
	var read ScopeObject
	err := c.api.Do(ctx, http.MethodGet, c.api.ProjectsURL(project, "envs", environment), nil,
		&read)
	return read, err
}

// readEnvironmentKey returns the API key that Permit made for the environment
// with ID environmentID in the project named project, by key or ID, with its
// secret.
func (c *apiKeyClient) readEnvironmentKey(ctx context.Context, project, environmentID string) (
	APIKeyRead, error,
) {
	var read APIKeyRead
	err := c.api.Do(ctx, http.MethodGet, c.api.APIKeysURL(project, environmentID), nil, &read)
	return read, err
}
