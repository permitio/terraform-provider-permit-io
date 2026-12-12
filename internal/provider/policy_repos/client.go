package policy_repos

import (
	"context"
	"net/http"

	"github.com/permitio/terraform-provider-permit-io/internal/provider/apiclient"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/common"
)

// policyRepoClient sends the policy repository requests through apiclient: the
// SDK has no calls for them. Each request names the project by key or ID, which
// the API takes in either form.
type policyRepoClient struct {
	api *apiclient.Client
}

// create creates the repository in body in project and returns it as the API
// returned it.
func (c *policyRepoClient) create(ctx context.Context, project string, body policyRepoCreate) (
	PolicyRepoRead, error,
) {
	var repo PolicyRepoRead
	err := c.api.Do(ctx, http.MethodPost, c.api.ProjectsURL(project, "repos"), body, &repo)
	return repo, err
}

// read returns the repository named repo in project.
func (c *policyRepoClient) read(ctx context.Context, project, repo string) (
	PolicyRepoRead, error,
) {
	var read PolicyRepoRead
	err := c.api.Do(ctx, http.MethodGet, c.api.ProjectsURL(project, "repos", repo), nil, &read)
	return read, err
}

// readActive returns the ID of the active repository of project, or "" when the
// project has none. The spec documents no answer for a project without an active
// repository; a 404 is taken as none.
func (c *policyRepoClient) readActive(ctx context.Context, project string) (string, error) {
	var active PolicyRepoRead
	err := c.api.Do(ctx, http.MethodGet, c.api.ProjectsURL(project, "repos", "active"), nil,
		&active)
	if common.IsNotFoundErr(err) {
		return "", nil
	}
	return active.ID, err
}

// readProject reads the project named project, to tell whether it exists.
func (c *policyRepoClient) readProject(ctx context.Context, project string) error {
	return c.api.Do(ctx, http.MethodGet, c.api.ProjectsURL(project), nil, nil)
}

// delete deletes the repository named repo in project.
func (c *policyRepoClient) delete(ctx context.Context, project, repo string) error {
	return c.api.Do(ctx, http.MethodDelete, c.api.ProjectsURL(project, "repos", repo), nil, nil)
}
