package group_resource_instance_role_assignments

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/permitio/permit-golang/pkg/permit"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/apiclient"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/common"
)

type groupResourceInstanceRoleAssignmentClient struct {
	// api sends every request of this client, except the tenant read of
	// groupTenantKey: the SDK has no calls for a group's roles.
	api *apiclient.Client
	// client reads the tenant that an import ID names, in groupTenantKey.
	client *permit.Client
}

// rolesURL returns the URL of the roles of group.
func (c *groupResourceInstanceRoleAssignmentClient) rolesURL(group string) string {
	return c.api.SchemaURL("groups", group, "roles")
}

// roleBody returns the body that assigns or removes the role of plan.
func roleBody(plan *GroupResourceInstanceRoleAssignmentModel) GroupAddRole {
	return GroupAddRole{
		Role:             plan.Role.ValueString(),
		Resource:         plan.Resource.ValueString(),
		ResourceInstance: plan.ResourceInstance.ValueString(),
		Tenant:           plan.Tenant.ValueString(),
	}
}

func (c *groupResourceInstanceRoleAssignmentClient) Create(ctx context.Context, plan *GroupResourceInstanceRoleAssignmentModel) error {
	err := c.api.Do(ctx, http.MethodPost, c.rolesURL(plan.Group.ValueString()),
		roleBody(plan), nil)
	if err != nil {
		return err
	}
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

// groupRolesPerPage is the largest page size the group roles endpoint accepts.
const groupRolesPerPage = 100

// GroupRoleRead is a role of a group, as the group's role list gives it. It is
// exported for apicoverage, which decodes the spec's answer to that list into it.
type GroupRoleRead struct {
	Key              string `json:"key"`
	ResourceInstance struct {
		Key string `json:"key"`
	} `json:"resource_instance"`
	Resource struct {
		Key string `json:"key"`
	} `json:"resource"`
}

// findRole walks the group's roles at rolesURL, as apiclient.WalkPages does, and
// reports whether the assignment in data is there.
func (c *groupResourceInstanceRoleAssignmentClient) findRole(ctx context.Context, rolesURL string,
	data GroupResourceInstanceRoleAssignmentModel) (bool, error) {
	list := apiclient.List{URL: rolesURL, PerPage: groupRolesPerPage, MaxPages: maxGroupRolePages}
	found, err := apiclient.WalkPages(ctx, c.api, list, func(item GroupRoleRead) bool {
		return item.Key == data.Role.ValueString() &&
			item.Resource.Key == data.Resource.ValueString() &&
			item.ResourceInstance.Key == data.ResourceInstance.ValueString()
	})
	if err != nil {
		return false, fmt.Errorf("list roles of group %q: %w", data.Group.ValueString(), err)
	}
	return found, nil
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
	return c.api.Do(ctx, http.MethodDelete, c.rolesURL(plan.Group.ValueString()),
		roleBody(plan), nil)
}

// groupTenant returns the tenant of group as the API gives it, by its key or its
// ID. The API keeps a group's roles in this tenant, whatever tenant the request
// that assigns or removes a role names.
func (c *groupResourceInstanceRoleAssignmentClient) groupTenant(
	ctx context.Context, group string,
) (string, error) {
	var result GroupTenantRead
	err := c.api.Do(ctx, http.MethodGet, c.api.SchemaURL("groups", "direct", group), nil,
		&result)
	if err != nil {
		return "", err
	}
	if result.GroupTenant == "" {
		return "", errors.New("the API answered without the group's tenant")
	}
	return result.GroupTenant, nil
}

// GroupTenantRead is the tenant of a group, as the API's direct read of the group
// gives it. It is exported for apicoverage, which decodes the spec's answer to that
// read into it.
type GroupTenantRead struct {
	GroupTenant string `json:"group_tenant"`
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
