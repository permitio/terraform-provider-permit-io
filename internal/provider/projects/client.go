package projects

import (
	"context"
	"net/http"

	"github.com/permitio/terraform-provider-permit-io/internal/provider/apiclient"
)

// projectClient sends the project requests through apiclient: the SDK leaves an
// empty description out of a create, reads a null description and an empty one
// alike, and does not keep the text of a timestamp. Each request names the project by
// key or ID, which the API takes in either form.
type projectClient struct {
	api *apiclient.Client
}

// create creates the project in body and returns it as the API returned it.
func (c *projectClient) create(ctx context.Context, body projectCreate) (projectRead, error) {
	var project projectRead
	err := c.api.Do(ctx, http.MethodPost, c.api.ProjectsURL(), body, &project)
	return project, err
}

// read returns the project named project.
func (c *projectClient) read(ctx context.Context, project string) (projectRead, error) {
	var read projectRead
	err := c.api.Do(ctx, http.MethodGet, c.api.ProjectsURL(project), nil, &read)
	return read, err
}

// update sends body for the project named project, and returns the project as the
// API returned it.
func (c *projectClient) update(ctx context.Context, project string, body projectUpdate) (
	projectRead, error,
) {
	var updated projectRead
	err := c.api.Do(ctx, http.MethodPatch, c.api.ProjectsURL(project), body, &updated)
	return updated, err
}

// delete deletes the project named project, with every environment in it.
func (c *projectClient) delete(ctx context.Context, project string) error {
	return c.api.Do(ctx, http.MethodDelete, c.api.ProjectsURL(project), nil, nil)
}
