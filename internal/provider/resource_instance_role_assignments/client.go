package resource_instance_role_assignments

import (
	"context"
	"fmt"
	"net/url"

	"github.com/permitio/permit-golang/pkg/models"
	"github.com/permitio/permit-golang/pkg/permit"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/apiclient"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/common"
)

// assignmentsPerPage is the page size Read asks the role assignment list for.
const assignmentsPerPage = 100

// maxAssignmentPages bounds how many pages Read lists, so that an API that keeps
// answering with other assignments cannot keep a refresh listing forever.
const maxAssignmentPages = 1000

type resourceInstanceRoleAssignmentClient struct {
	// client assigns and unassigns the role.
	client *permit.Client
	// api sends the list request of Read, since the SDK's RoleAssignments.List
	// cannot filter by resource instance.
	api *apiclient.Client
}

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
	list := apiclient.List{
		URL: c.api.FactsURL("role_assignments"),
		Query: url.Values{
			"user":              {data.User.ValueString()},
			"role":              {data.Role.ValueString()},
			"tenant":            {data.Tenant.ValueString()},
			"resource_instance": {resourceInstance},
		},
		PerPage:  assignmentsPerPage,
		MaxPages: maxAssignmentPages,
	}

	var assignment models.RoleAssignmentRead
	found, err := apiclient.WalkPages(ctx, c.api, list, func(item models.RoleAssignmentRead) bool {
		assignment = item
		return item.ResourceInstance != nil && *item.ResourceInstance == resourceInstance
	})
	if err != nil {
		return ResourceInstanceRoleAssignmentModel{}, fmt.Errorf(
			"list role assignments of role %q to user %q in tenant %q on %q: %w",
			data.Role.ValueString(), data.User.ValueString(), data.Tenant.ValueString(),
			resourceInstance, err)
	}
	if !found {
		return ResourceInstanceRoleAssignmentModel{},
			fmt.Errorf("resource instance role assignment %w", common.ErrNotFound)
	}
	return tfModelFromRoleAssignmentRead(assignment), nil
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
