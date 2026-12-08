package resource_instance_role_assignments

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/permitio/permit-golang/pkg/models"
	"github.com/permitio/permit-golang/pkg/permit"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/common"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/config"
)

// assignmentsPerPage is the page size Read asks the role assignment list for.
const assignmentsPerPage = 100

// maxAssignmentPages bounds how many pages Read lists, so that an API that keeps
// answering with other assignments cannot keep a refresh listing forever.
const maxAssignmentPages = 1000

type resourceInstanceRoleAssignmentClient struct {
	// client assigns and unassigns the role.
	client *permit.Client
	// api is the provider's connection to the Permit API, which Read lists the
	// assignment through. It is nil when the provider has not been configured.
	api *config.API
}

// errNotConfigured is the error of a read made before the provider was configured,
// when there is no API URL, API key or HTTP client to send it with.
var errNotConfigured = errors.New("the Permit.io provider is not configured, so there is " +
	"no API URL, API key or HTTP client to send the request with")

// errNoEnvironment is the error of a read made with an API key that is not scoped
// to one environment, which the role assignment list path must name.
var errNoEnvironment = errors.New("the Permit.io API key is not scoped to an environment, " +
	"so there is no project and environment to list role assignments in; use an " +
	"environment API key")

func (c *resourceInstanceRoleAssignmentClient) Create(ctx context.Context, plan *ResourceInstanceRoleAssignmentModel) error {
	resourceInstance := fmt.Sprintf("%s:%s", plan.Resource.ValueString(), plan.ResourceInstance.ValueString())

	assignment, err := c.client.Api.Users.AssignResourceRole(
		ctx,
		plan.User.ValueString(),
		plan.Role.ValueString(),
		plan.Tenant.ValueString(),
		resourceInstance,
	)
	if err != nil {
		return err
	}
	*plan = tfModelFromRoleAssignmentRead(*assignment)
	return nil
}

// Read lists the user's assignments of the role in the tenant on the resource
// instance. That list holds this assignment and no other, so one request finds it
// or shows it gone. Read asks for the next page only while a page holds other
// assignments alone, which only an API that ignored the filter would send.
func (c *resourceInstanceRoleAssignmentClient) Read(ctx context.Context, data ResourceInstanceRoleAssignmentModel) (ResourceInstanceRoleAssignmentModel, error) {
	resourceInstance := fmt.Sprintf("%s:%s", data.Resource.ValueString(), data.ResourceInstance.ValueString())

	for page := 1; page <= maxAssignmentPages; page++ {
		assignments, err := c.listAssignmentsPage(ctx, data, resourceInstance, page)
		if err != nil {
			return ResourceInstanceRoleAssignmentModel{},
				fmt.Errorf("list role assignments (page %d): %w", page, err)
		}
		if len(assignments) == 0 {
			return ResourceInstanceRoleAssignmentModel{},
				fmt.Errorf("resource instance role assignment %w", common.ErrNotFound)
		}
		for _, a := range assignments {
			if a.ResourceInstance != nil && *a.ResourceInstance == resourceInstance {
				return tfModelFromRoleAssignmentRead(a), nil
			}
		}
	}

	return ResourceInstanceRoleAssignmentModel{}, fmt.Errorf(
		"list role assignments: stopped after %d pages of up to %d assignments of role %q "+
			"to user %q in tenant %q on %q without reaching the last page",
		maxAssignmentPages, assignmentsPerPage, data.Role.ValueString(),
		data.User.ValueString(), data.Tenant.ValueString(), resourceInstance)
}

// listAssignmentsPage lists one page of the user's assignments of the role in the
// tenant on resourceInstance, written resource:instance. It sends the request
// itself, through the provider's connection, because the SDK's
// RoleAssignments.List cannot filter by resource instance.
func (c *resourceInstanceRoleAssignmentClient) listAssignmentsPage(ctx context.Context,
	data ResourceInstanceRoleAssignmentModel, resourceInstance string, page int,
) ([]models.RoleAssignmentRead, error) {
	if c.api == nil || c.api.HTTPClient == nil {
		return nil, errNotConfigured
	}
	if c.api.ProjectID == "" || c.api.EnvironmentID == "" {
		return nil, errNoEnvironment
	}
	query := url.Values{
		"user":              {data.User.ValueString()},
		"role":              {data.Role.ValueString()},
		"tenant":            {data.Tenant.ValueString()},
		"resource_instance": {resourceInstance},
		"page":              {strconv.Itoa(page)},
		"per_page":          {strconv.Itoa(assignmentsPerPage)},
	}
	listURL := fmt.Sprintf("%s/v2/facts/%s/%s/role_assignments?%s",
		strings.TrimSuffix(c.api.URL, "/"), url.PathEscape(c.api.ProjectID),
		url.PathEscape(c.api.EnvironmentID), query.Encode())

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, listURL, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.api.Key)

	resp, err := c.api.HTTPClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to execute request: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response body: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, common.NewAPIStatusError(resp.StatusCode, body, c.api.Key)
	}

	var assignments []models.RoleAssignmentRead
	if err := json.Unmarshal(body, &assignments); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}
	return assignments, nil
}

func (c *resourceInstanceRoleAssignmentClient) Delete(ctx context.Context, plan *ResourceInstanceRoleAssignmentModel) error {
	resourceInstance := fmt.Sprintf("%s:%s", plan.Resource.ValueString(), plan.ResourceInstance.ValueString())

	_, err := c.client.Api.Users.UnassignResourceRole(
		ctx,
		plan.User.ValueString(),
		plan.Role.ValueString(),
		plan.Tenant.ValueString(),
		resourceInstance,
	)
	return err
}
