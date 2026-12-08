package roles

import (
	"context"
	"github.com/permitio/permit-golang/pkg/models"
	"github.com/permitio/permit-golang/pkg/permit"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/common"
	"github.com/samber/lo"
)

type roleClient struct {
	client *permit.Client
}

func (c *roleClient) Create(ctx context.Context, plan roleModel) (roleModel, error) {
	permissions, err := common.ConvertElementsToSlice[string](ctx, plan.Permissions.Elements())

	if err != nil {
		return roleModel{}, err
	}

	extends, err := common.ConvertElementsToSlice[string](ctx, plan.Extends.Elements())

	if err != nil {
		return roleModel{}, err
	}

	var createdModel roleModel
	if plan.isResourceRole() {
		roleCreate := models.ResourceRoleCreate{
			Key:         plan.Key.ValueString(),
			Name:        plan.Name.ValueString(),
			Description: common.KnownStringPointer(plan.Description),
			Permissions: permissions,
			Extends:     extends,
		}

		createdRole, err := c.client.Api.ResourceRoles.Create(ctx, plan.Resource.ValueString(), roleCreate)

		if err != nil {
			return roleModel{}, err
		}

		createdModel = tfModelFromResourceRoleRead(plan.Resource.ValueString(), *createdRole)
	} else {
		roleCreate := models.RoleCreate{
			Key:         plan.Key.ValueString(),
			Name:        plan.Name.ValueString(),
			Description: common.KnownStringPointer(plan.Description),
			Permissions: permissions,
			Extends:     extends,
		}

		createdRole, err := c.client.Api.Roles.Create(ctx, roleCreate)

		if err != nil {
			return roleModel{}, err
		}

		createdModel = tfModelFromRoleRead(*createdRole)
	}

	return createdModel, nil
}

func (c *roleClient) Read(ctx context.Context, key string, resourceKey *string) (roleModel, error) {
	var createdModel roleModel

	if resourceKey != nil {
		roleRead, err := c.client.Api.ResourceRoles.Get(ctx, *resourceKey, key)

		if err != nil {
			return roleModel{}, err
		}

		createdModel = tfModelFromResourceRoleRead(*resourceKey, *roleRead)
	} else {
		roleRead, err := c.client.Api.Roles.Get(ctx, key)

		if err != nil {
			return roleModel{}, err
		}

		createdModel = tfModelFromRoleRead(*roleRead)
	}

	return createdModel, nil
}

// configuredSets says which of a role's sets the configuration sets.
type configuredSets struct {
	permissions bool
	extends     bool
}

// Update changes the role to match plan. It changes the role's permissions and
// the roles it extends only when configured says the configuration sets them, so
// Permit keeps a set the configuration leaves out as it is at apply time,
// including a change made after the plan.
func (c *roleClient) Update(ctx context.Context, plan roleModel, configured configuredSets) (
	roleModel, error,
) {
	desiredPermissions, err := common.ConvertElementsToSlice[string](ctx, plan.Permissions.Elements())

	if err != nil {
		return roleModel{}, err
	}

	// A nil extends leaves the field out of the PATCH body, so Permit keeps it.
	var extends []string
	if configured.extends {
		extends, err = common.ConvertElementsToSlice[string](ctx, plan.Extends.Elements())
		if err != nil {
			return roleModel{}, err
		}
	}

	var updatedModel roleModel
	if plan.isResourceRole() {
		resourceKey := plan.Resource.ValueString()
		roleKey := plan.Key.ValueString()

		// PATCH only name/description/extends — permissions are handled separately
		// via dedicated endpoints to avoid server-side errors with large permission sets.
		roleUpdate := models.ResourceRoleUpdate{
			Name:        plan.Name.ValueStringPointer(),
			Description: common.KnownStringPointer(plan.Description),
			Extends:     extends,
		}

		_, err = c.client.Api.ResourceRoles.Update(ctx, resourceKey, roleKey, roleUpdate)
		if err != nil {
			return roleModel{}, err
		}

		if configured.permissions {
			// Read current role to get current permissions for diff calculation
			currentRole, err := c.client.Api.ResourceRoles.Get(ctx, resourceKey, roleKey)
			if err != nil {
				return roleModel{}, err
			}

			// Compute permission diff and apply incrementally
			toRemove, toAdd := lo.Difference(currentRole.Permissions, desiredPermissions)

			if len(toRemove) > 0 {
				_, err = c.client.Api.ResourceRoles.RemovePermissions(
					ctx, resourceKey, roleKey,
					*models.NewRemoveRolePermissions(toRemove),
				)
				if err != nil {
					return roleModel{}, err
				}
			}

			if len(toAdd) > 0 {
				_, err = c.client.Api.ResourceRoles.AssignPermissions(
					ctx, resourceKey, roleKey,
					*models.NewAddRolePermissions(toAdd),
				)
				if err != nil {
					return roleModel{}, err
				}
			}
		}

		// Read final state
		finalRole, err := c.client.Api.ResourceRoles.Get(ctx, resourceKey, roleKey)
		if err != nil {
			return roleModel{}, err
		}

		updatedModel = tfModelFromResourceRoleRead(resourceKey, *finalRole)
	} else {
		roleKey := plan.Key.ValueString()

		// PATCH only name/description/extends — permissions are handled separately
		// via dedicated endpoints to avoid server-side errors with large permission sets.
		roleUpdate := models.RoleUpdate{
			Name:        plan.Name.ValueStringPointer(),
			Description: common.KnownStringPointer(plan.Description),
			Extends:     extends,
		}

		_, err = c.client.Api.Roles.Update(ctx, roleKey, roleUpdate)
		if err != nil {
			return roleModel{}, err
		}

		if configured.permissions {
			// Read current role to get current permissions for diff calculation
			currentRole, err := c.client.Api.Roles.Get(ctx, roleKey)
			if err != nil {
				return roleModel{}, err
			}

			// Compute permission diff and apply incrementally
			toRemove, toAdd := lo.Difference(currentRole.Permissions, desiredPermissions)

			if len(toRemove) > 0 {
				err = c.client.Api.Roles.RemovePermissions(ctx, roleKey, toRemove)
				if err != nil {
					return roleModel{}, err
				}
			}

			if len(toAdd) > 0 {
				err = c.client.Api.Roles.AssignPermissions(ctx, roleKey, toAdd)
				if err != nil {
					return roleModel{}, err
				}
			}
		}

		// Read final state
		finalRole, err := c.client.Api.Roles.Get(ctx, roleKey)
		if err != nil {
			return roleModel{}, err
		}

		updatedModel = tfModelFromRoleRead(*finalRole)
	}

	return updatedModel, nil
}

func (c *roleClient) Delete(ctx context.Context, key string, resourceKey *string) error {
	if resourceKey != nil {
		return c.client.Api.ResourceRoles.Delete(ctx, *resourceKey, key)
	} else {
		return c.client.Api.Roles.Delete(ctx, key)
	}
}
