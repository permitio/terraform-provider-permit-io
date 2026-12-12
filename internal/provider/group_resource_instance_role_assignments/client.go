package group_resource_instance_role_assignments

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"

	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/permitio/permit-golang/pkg/permit"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/common"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/config"
)

type groupResourceInstanceRoleAssignmentClient struct {
	// api is the provider's connection to the Permit API, which every request of
	// this client goes through, except the tenant read of groupTenantKey.
	api config.API
	// client reads the tenant that an import ID names, in groupTenantKey.
	client *permit.Client
}

// groupsURL returns the URL of the groups in the project and environment of the
// provider's API key.
func (c *groupResourceInstanceRoleAssignmentClient) groupsURL() string {
	return fmt.Sprintf("%s/v2/schema/%s/%s/groups", c.api.URL,
		url.PathEscape(c.api.ProjectID), url.PathEscape(c.api.EnvironmentID))
}

// rolesURL returns the URL of the roles of group.
func (c *groupResourceInstanceRoleAssignmentClient) rolesURL(group string) string {
	return c.groupsURL() + "/" + url.PathEscape(group) + "/roles"
}

// authorize sets the provider's API key and the JSON content type on req.
func (c *groupResourceInstanceRoleAssignmentClient) authorize(req *http.Request) {
	req.Header.Set("Authorization", "Bearer "+c.api.Key)
	req.Header.Set("Content-Type", "application/json")
}

func (c *groupResourceInstanceRoleAssignmentClient) Create(ctx context.Context, plan *GroupResourceInstanceRoleAssignmentModel) error {
	// Prepare request body
	body := GroupAddRole{
		Role:             plan.Role.ValueString(),
		Resource:         plan.Resource.ValueString(),
		ResourceInstance: plan.ResourceInstance.ValueString(),
		Tenant:           plan.Tenant.ValueString(),
	}

	bodyJSON, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("failed to marshal request body: %w", err)
	}

	// Create HTTP request
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		c.rolesURL(plan.Group.ValueString()), bytes.NewBuffer(bodyJSON))
	if err != nil {
		return fmt.Errorf("failed to create request: %w", err)
	}
	c.authorize(req)

	// Execute request
	resp, err := c.api.HTTPClient.Do(req)
	if err != nil {
		return fmt.Errorf("failed to execute request: %w", err)
	}
	defer resp.Body.Close()

	// Read response body
	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("failed to read response body: %w", err)
	}

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		return common.NewAPIStatusError(resp.StatusCode, respBody, c.api.Key)
	}

	// Generate ID for Terraform state
	plan.Id = plan.Group
	return nil
}

// Read returns data when the group has the role on the instance, with id set to
// the group key, which an import leaves unset. The group's roles carry no tenant,
// so Read cannot check data's tenant against the instance's.
func (c *groupResourceInstanceRoleAssignmentClient) Read(ctx context.Context, data GroupResourceInstanceRoleAssignmentModel) (GroupResourceInstanceRoleAssignmentModel, error) {
	rolesURL := c.rolesURL(data.Group.ValueString())
	found, err := c.findRole(ctx, rolesURL, data)
	// The pages are not a snapshot of the group's roles. A role removed during the
	// walk shifts later roles onto pages already read, and a page's total_count can
	// already leave out a role that its data still holds, which ends the walk early.
	// Either hides a role that still exists, so a miss gets one more walk before the
	// assignment counts as gone.
	if err == nil && !found {
		found, err = c.findRole(ctx, rolesURL, data)
	}
	if err != nil {
		return GroupResourceInstanceRoleAssignmentModel{}, err
	}
	if !found {
		return GroupResourceInstanceRoleAssignmentModel{},
			fmt.Errorf("group resource instance role assignment %w", common.ErrNotFound)
	}

	data.Id = data.Group
	return data, nil
}

// maxGroupRolePages bounds how many pages findRole reads, so that an API that
// keeps answering with pages of roles cannot keep a refresh listing forever. It
// allows 100,000 roles of one group.
const maxGroupRolePages = 1000

// findRole walks the group's roles page by page and reports whether the assignment
// is there. The walk ends on an empty page, or once it has seen as many roles as
// the total_count of a page that has one. A page can hold fewer roles than it was
// asked for and still not be the last, since total_count counts roles that the
// API leaves out of the pages, so a short page does not end the walk.
func (c *groupResourceInstanceRoleAssignmentClient) findRole(ctx context.Context, rolesURL string,
	data GroupResourceInstanceRoleAssignmentModel) (bool, error) {
	seen := 0
	for page := 1; page <= maxGroupRolePages; page++ {
		result, err := c.listRolesPage(ctx, rolesURL, page)
		if err != nil {
			return false, fmt.Errorf(
				"list roles of group %q (page %d): %w", data.Group.ValueString(), page, err)
		}

		for _, item := range result.Data {
			if item.Key == data.Role.ValueString() &&
				item.Resource.Key == data.Resource.ValueString() &&
				item.ResourceInstance.Key == data.ResourceInstance.ValueString() {
				return true, nil
			}
		}

		seen += len(result.Data)
		if len(result.Data) == 0 || result.TotalCount != nil && seen >= *result.TotalCount {
			return false, nil
		}
	}
	return false, fmt.Errorf("list roles of group %q: stopped after %d pages of up to %d "+
		"roles without reaching the last page",
		data.Group.ValueString(), maxGroupRolePages, groupRolesPerPage)
}

// groupRolesPerPage is the largest page size the group roles endpoint accepts.
const groupRolesPerPage = 100

type groupRolesPage struct {
	Data []struct {
		Key              string `json:"key"`
		ResourceInstance struct {
			Key string `json:"key"`
		} `json:"resource_instance"`
		Resource struct {
			Key string `json:"key"`
		} `json:"resource"`
	} `json:"data"`
	// TotalCount is nil when the response leaves total_count out.
	TotalCount *int `json:"total_count"`
}

// listRolesPage fetches one page of up to groupRolesPerPage roles from rolesURL.
func (c *groupResourceInstanceRoleAssignmentClient) listRolesPage(
	ctx context.Context, rolesURL string, page int,
) (groupRolesPage, error) {
	query := url.Values{
		"page":     {strconv.Itoa(page)},
		"per_page": {strconv.Itoa(groupRolesPerPage)},
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rolesURL+"?"+query.Encode(), nil)
	if err != nil {
		return groupRolesPage{}, fmt.Errorf("failed to create request: %w", err)
	}
	c.authorize(req)

	resp, err := c.api.HTTPClient.Do(req)
	if err != nil {
		return groupRolesPage{}, fmt.Errorf("failed to execute request: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return groupRolesPage{}, fmt.Errorf("failed to read response body: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return groupRolesPage{}, common.NewAPIStatusError(resp.StatusCode, respBody, c.api.Key)
	}

	var result groupRolesPage
	if err := json.Unmarshal(respBody, &result); err != nil {
		return groupRolesPage{}, fmt.Errorf("failed to parse response: %w", err)
	}

	return result, nil
}

// confirmRemoved checks, after the API answered the removal of the assignment in
// data with 404, that the group no longer has the role on the instance. The API
// answers 404 when the group, the role or the instance is gone, but may answer it
// too for a tenant other than the group's, which Read cannot check. It returns nil
// when the group or the role is gone, and otherwise an error that does not count
// as not found. When the group still has the role, the error names the group's
// tenant and the import ID with it, since an import accepts only that tenant.
func (c *groupResourceInstanceRoleAssignmentClient) confirmRemoved(ctx context.Context,
	data GroupResourceInstanceRoleAssignmentModel,
) error {
	_, err := c.Read(ctx, data)
	if common.IsNotFoundErr(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("the API answered the removal with 404 Not Found, and listing the "+
			"roles of group %q to check that it no longer has the role failed: %w",
			data.Group.ValueString(), err)
	}
	kept := fmt.Sprintf("the API answered the removal with 404 Not Found, but group %q still "+
		"has role %q on %s:%s", data.Group.ValueString(), data.Role.ValueString(),
		data.Resource.ValueString(), data.ResourceInstance.ValueString())
	groupTenant, err := c.groupTenant(ctx, data.Group.ValueString())
	if err != nil {
		// %v, not %w: the group's roles were just listed, so a group that is not
		// found here must not make the removal count as done.
		return fmt.Errorf("%s. Remove the assignment from the state with terraform state rm "+
			"and import it with the group's tenant, which reading the group failed to "+
			"return: %v", kept, err)
	}
	data.Tenant = types.StringValue(groupTenant)
	return fmt.Errorf("%s. Group %q belongs to tenant %q, and Permit keeps a group's roles "+
		"in the group's tenant, whatever tenant the assignment names. Remove the "+
		"assignment from the state with terraform state rm, set tenant to %q in the "+
		"configuration and import it as %q", kept, data.Group.ValueString(), groupTenant,
		groupTenant, assignmentID(data))
}

func (c *groupResourceInstanceRoleAssignmentClient) Delete(ctx context.Context, plan *GroupResourceInstanceRoleAssignmentModel) error {
	// Prepare request body
	body := GroupAddRole{
		Role:             plan.Role.ValueString(),
		Resource:         plan.Resource.ValueString(),
		ResourceInstance: plan.ResourceInstance.ValueString(),
		Tenant:           plan.Tenant.ValueString(),
	}

	bodyJSON, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("failed to marshal request body: %w", err)
	}

	// Create HTTP request
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete,
		c.rolesURL(plan.Group.ValueString()), bytes.NewBuffer(bodyJSON))
	if err != nil {
		return fmt.Errorf("failed to create request: %w", err)
	}
	c.authorize(req)

	// Execute request
	resp, err := c.api.HTTPClient.Do(req)
	if err != nil {
		return fmt.Errorf("failed to execute request: %w", err)
	}
	defer resp.Body.Close()

	// Read response body for error details
	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("failed to read response body: %w", err)
	}

	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusOK {
		return common.NewAPIStatusError(resp.StatusCode, respBody, c.api.Key)
	}

	return nil
}

// groupTenant returns the tenant of group as the API gives it, by its key or its
// ID. The API keeps a group's roles in this tenant, whatever tenant the request
// that assigns or removes a role names.
func (c *groupResourceInstanceRoleAssignmentClient) groupTenant(
	ctx context.Context, group string,
) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		c.groupsURL()+"/direct/"+url.PathEscape(group), nil)
	if err != nil {
		return "", fmt.Errorf("failed to create request: %w", err)
	}
	c.authorize(req)

	resp, err := c.api.HTTPClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("failed to execute request: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", fmt.Errorf("failed to read response body: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return "", common.NewAPIStatusError(resp.StatusCode, respBody, c.api.Key)
	}

	var result struct {
		GroupTenant string `json:"group_tenant"`
	}
	if err := json.Unmarshal(respBody, &result); err != nil {
		return "", fmt.Errorf("failed to parse response: %w", err)
	}
	if result.GroupTenant == "" {
		return "", errors.New("the API answered without the group's tenant")
	}
	return result.GroupTenant, nil
}

// groupTenantKey returns the key of tenant, which an import ID names by key or ID,
// and whether tenant is groupTenant, which the API gives by key or ID. When the two
// are equal as written and tenant is not an ID, it returns tenant as written.
// Otherwise it reads tenant and compares both its key and its ID with groupTenant,
// so that an import by ID stores the key. A tenant that does not exist is not the
// group's.
func (c *groupResourceInstanceRoleAssignmentClient) groupTenantKey(
	ctx context.Context, tenant, groupTenant string,
) (string, bool, error) {
	if tenant == groupTenant && !common.HasIDForm(tenant) {
		return tenant, true, nil
	}
	read, err := c.client.Api.Tenants.Get(ctx, tenant)
	if common.IsNotFoundErr(err) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	if read.Key != groupTenant && read.Id != groupTenant {
		return "", false, nil
	}
	return read.Key, true, nil
}
