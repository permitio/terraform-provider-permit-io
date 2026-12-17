package resource_instance_role_assignments

import (
	"context"
	"fmt"
	"net/url"

	permit "github.com/permitio/permit-golang/v2"
	"github.com/permitio/permit-golang/v2/models"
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
	// api sends the list request of Read through the provider's own paged walk,
	// which filters by resource instance and bounds how many pages it reads.
	api *apiclient.Client
}

func (c *resourceInstanceRoleAssignmentClient) Create(ctx context.Context, plan *ResourceInstanceRoleAssignmentModel) error {
	resourceInstance := fmt.Sprintf("%s:%s", plan.Resource.ValueString(), plan.ResourceInstance.ValueString())

	assignment, err := c.client.Users.AssignRole(
		ctx,
		plan.User.ValueString(),
		models.UserRoleCreate{
			Role:             plan.Role.ValueString(),
			Tenant:           plan.Tenant.ValueString(),
			ResourceInstance: resourceInstance,
		},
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
		return item.ResourceInstance == resourceInstance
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
	// A reply that omits the assignment's required fields decodes into zero values;
	// reject it rather than write an empty id, user and role to state, as the v1 SDK's
	// validating decode did.
	if assignment.ID == "" {
		return ResourceInstanceRoleAssignmentModel{}, fmt.Errorf(
			"list role assignments of role %q to user %q in tenant %q on %q: "+
				"the API listed a matching assignment without an id",
			data.Role.ValueString(), data.User.ValueString(), data.Tenant.ValueString(),
			resourceInstance)
	}
	return tfModelFromRoleAssignmentRead(assignment), nil
}

func (c *resourceInstanceRoleAssignmentClient) Delete(ctx context.Context, plan *ResourceInstanceRoleAssignmentModel) error {
	resourceInstance := fmt.Sprintf("%s:%s", plan.Resource.ValueString(), plan.ResourceInstance.ValueString())

	err := c.client.Users.UnassignRole(
		ctx,
		plan.User.ValueString(),
		models.UserRoleRemove{
			Role:             plan.Role.ValueString(),
			Tenant:           plan.Tenant.ValueString(),
			ResourceInstance: resourceInstance,
		},
	)
	return err
}
