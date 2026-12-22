package environments

import (
	"context"
	"net/http"

	"github.com/permitio/terraform-provider-permit-io/internal/provider/apiclient"
)

// environmentClient sends the environment requests through apiclient: the SDK
// leaves an empty description or custom branch name out of a create, reads a null
// one and an empty one alike, and does not keep the text of a timestamp. Each request
// names the project and the environment by key or ID, which the API takes in either
// form.
type environmentClient struct {
	api *apiclient.Client
}

// create creates the environment in body in project and returns it as the API
// returned it.
func (c *environmentClient) create(ctx context.Context, project string,
	body environmentCreate,
) (environmentRead, error) {
	var environment environmentRead
	err := c.api.Do(ctx, http.MethodPost, c.api.ProjectsURL(project, "envs"), body,
		&environment)
	return environment, err
}

// read returns the environment named environment in project.
func (c *environmentClient) read(ctx context.Context, project, environment string) (
	environmentRead, error,
) {
	var read environmentRead
	err := c.api.Do(ctx, http.MethodGet, c.api.ProjectsURL(project, "envs", environment), nil,
		&read)
	return read, err
}

// readProject reads the project named project, to tell whether it exists.
func (c *environmentClient) readProject(ctx context.Context, project string) error {
	return c.api.Do(ctx, http.MethodGet, c.api.ProjectsURL(project), nil, nil)
}

// update sends body for the environment named environment in project, and returns
// the environment as the API returned it.
func (c *environmentClient) update(ctx context.Context, project, environment string,
	body environmentUpdate,
) (environmentRead, error) {
	var updated environmentRead
	err := c.api.Do(ctx, http.MethodPatch, c.api.ProjectsURL(project, "envs", environment),
		body, &updated)
	return updated, err
}

// delete deletes the environment named environment in project, with everything in
// it.
func (c *environmentClient) delete(ctx context.Context, project, environment string) error {
	return c.api.Do(ctx, http.MethodDelete, c.api.ProjectsURL(project, "envs", environment),
		nil, nil)
}
