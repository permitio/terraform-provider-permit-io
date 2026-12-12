package roles

import (
	"context"
	"fmt"
	"net/http"

	"github.com/permitio/permit-golang/pkg/permit"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/apiclient"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/common"
	"github.com/samber/lo"
)

type roleClient struct {
	client *permit.Client
	// api sends every request but the delete. The provider decodes the answers into
	// RoleRead, since the SDK cannot decode a role whose attributes are not all
	// strings, and sends the attributes as null to clear them, which the SDK cannot.
	api *apiclient.Client
}

// roleCreate is the body of a request that creates a top-level role or a role of
// a resource. Attributes left out of the configuration are left out of it.
type roleCreate struct {
	Key         string         `json:"key"`
	Name        string         `json:"name"`
	Description *string        `json:"description,omitempty"`
	Permissions []string       `json:"permissions"`
	Extends     []string       `json:"extends"`
	Attributes  map[string]any `json:"attributes,omitempty"`
}

// roleUpdate is the body of a request that updates a top-level role or a role of a
// resource. Permit keeps a field the body leaves out: a nil Extends, and the
// attributes when neither the plan nor the prior state has them.
type roleUpdate struct {
	Name        string                     `json:"name"`
	Description *string                    `json:"description,omitempty"`
	Extends     []string                   `json:"extends,omitzero"`
	Attributes  common.ClearableJSONObject `json:"attributes,omitzero"`
}

// rolePermissions is the body of a request that adds permissions to a role or
// removes them.
type rolePermissions struct {
	Permissions []string `json:"permissions"`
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
	attributes, err := common.OptionalJSONObject(plan.Attributes)
	if err != nil {
		return roleModel{}, fmt.Errorf("attributes: %w", err)
	}
	body := roleCreate{
		Key:         plan.Key.ValueString(),
		Name:        plan.Name.ValueString(),
		Description: common.KnownStringPointer(plan.Description),
		Permissions: permissions,
		Extends:     extends,
		Attributes:  attributes,
	}

	var created RoleRead
	if plan.isResourceRole() {
		created, err = c.createResourceRole(ctx, plan.Resource.ValueString(), body)
	} else {
		created, err = c.createRole(ctx, body)
	}
	if err != nil {
		return roleModel{}, err
	}
	return tfModelFromRoleRead(created, plan.Resource.ValueStringPointer(), plan.Attributes)
}

// Read returns the role with the key and resource of prior, the prior state or the
// data source's configuration; see tfModelFromRoleRead.
func (c *roleClient) Read(ctx context.Context, prior roleModel) (roleModel, error) {
	resourceKey := prior.Resource.ValueStringPointer()
	read, err := c.read(ctx, resourceKey, prior.Key.ValueString())
	if err != nil {
		return roleModel{}, err
	}
	return tfModelFromRoleRead(read, resourceKey, prior.Attributes)
}

// configuredSets says which of a role's sets the configuration sets.
type configuredSets struct {
	permissions bool
	extends     bool
}

// Update changes the role to match plan. Planned attributes that are an empty
// object are sent as null, which clears them, and null or unknown ones are left
// out, which keeps them (see common.ClearableJSONObjectOf). It changes the role's
// permissions and the roles it extends only when configured says the configuration
// sets them, so Permit keeps a set the configuration leaves out as it is at apply
// time, including a change made after the plan.
func (c *roleClient) Update(ctx context.Context, plan roleModel,
	configured configuredSets,
) (roleModel, error) {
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
	attributes, err := common.ClearableJSONObjectOf(plan.Attributes)
	if err != nil {
		return roleModel{}, fmt.Errorf("attributes: %w", err)
	}

	resourceKey := plan.Resource.ValueStringPointer()
	roleKey := plan.Key.ValueString()

	// The PATCH sends only name, description, extends and attributes. Permissions are
	// changed through their own requests, which avoids server-side errors with large
	// permission sets.
	err = c.update(ctx, resourceKey, roleKey, roleUpdate{
		Name:        plan.Name.ValueString(),
		Description: common.KnownStringPointer(plan.Description),
		Extends:     extends,
		Attributes:  attributes,
	})
	if err != nil {
		return roleModel{}, err
	}

	if configured.permissions {
		current, err := c.read(ctx, resourceKey, roleKey)
		if err != nil {
			return roleModel{}, err
		}
		toRemove, toAdd := lo.Difference(current.Permissions, desiredPermissions)
		if len(toRemove) > 0 {
			if err := c.removePermissions(ctx, resourceKey, roleKey, toRemove); err != nil {
				return roleModel{}, err
			}
		}
		if len(toAdd) > 0 {
			if err := c.assignPermissions(ctx, resourceKey, roleKey, toAdd); err != nil {
				return roleModel{}, err
			}
		}
	}

	final, err := c.read(ctx, resourceKey, roleKey)
	if err != nil {
		return roleModel{}, err
	}
	return tfModelFromRoleRead(final, resourceKey, plan.Attributes)
}

func (c *roleClient) Delete(ctx context.Context, key string, resourceKey *string) error {
	if resourceKey != nil {
		return c.client.Api.ResourceRoles.Delete(ctx, *resourceKey, key)
	}
	return c.client.Api.Roles.Delete(ctx, key)
}

// read reads the role with key roleKey: a role of the resource with key
// resourceKey, or a top-level role when resourceKey is nil.
func (c *roleClient) read(ctx context.Context, resourceKey *string, roleKey string) (
	RoleRead, error,
) {
	if resourceKey != nil {
		return c.readResourceRole(ctx, *resourceKey, roleKey)
	}
	return c.readRole(ctx, roleKey)
}

// update sends body as the update of the role read reads.
func (c *roleClient) update(ctx context.Context, resourceKey *string, roleKey string,
	body roleUpdate,
) error {
	if resourceKey != nil {
		return c.updateResourceRole(ctx, *resourceKey, roleKey, body)
	}
	return c.updateRole(ctx, roleKey, body)
}

// assignPermissions adds permissions to the role read reads.
func (c *roleClient) assignPermissions(ctx context.Context, resourceKey *string,
	roleKey string, permissions []string,
) error {
	if resourceKey != nil {
		return c.assignResourceRolePermissions(ctx, *resourceKey, roleKey, permissions)
	}
	return c.assignRolePermissions(ctx, roleKey, permissions)
}

// removePermissions removes permissions from the role read reads.
func (c *roleClient) removePermissions(ctx context.Context, resourceKey *string,
	roleKey string, permissions []string,
) error {
	if resourceKey != nil {
		return c.removeResourceRolePermissions(ctx, *resourceKey, roleKey, permissions)
	}
	return c.removeRolePermissions(ctx, roleKey, permissions)
}

func (c *roleClient) createRole(ctx context.Context, body roleCreate) (RoleRead, error) {
	var created RoleRead
	err := c.api.Do(ctx, http.MethodPost, c.api.SchemaURL("roles"), body, &created)
	return created, err
}

func (c *roleClient) createResourceRole(ctx context.Context, resourceKey string,
	body roleCreate,
) (RoleRead, error) {
	var created RoleRead
	err := c.api.Do(ctx, http.MethodPost, c.api.SchemaURL("resources", resourceKey, "roles"),
		body, &created)
	return created, err
}

func (c *roleClient) readRole(ctx context.Context, roleKey string) (RoleRead, error) {
	var read RoleRead
	err := c.api.Do(ctx, http.MethodGet, c.api.SchemaURL("roles", roleKey), nil, &read)
	return read, err
}

func (c *roleClient) readResourceRole(ctx context.Context, resourceKey, roleKey string) (
	RoleRead, error,
) {
	var read RoleRead
	err := c.api.Do(ctx, http.MethodGet,
		c.api.SchemaURL("resources", resourceKey, "roles", roleKey), nil, &read)
	return read, err
}

func (c *roleClient) updateRole(ctx context.Context, roleKey string, body roleUpdate) error {
	return c.api.Do(ctx, http.MethodPatch, c.api.SchemaURL("roles", roleKey), body, nil)
}

func (c *roleClient) updateResourceRole(ctx context.Context, resourceKey, roleKey string,
	body roleUpdate,
) error {
	return c.api.Do(ctx, http.MethodPatch,
		c.api.SchemaURL("resources", resourceKey, "roles", roleKey), body, nil)
}

func (c *roleClient) assignRolePermissions(ctx context.Context, roleKey string,
	permissions []string,
) error {
	return c.api.Do(ctx, http.MethodPost, c.api.SchemaURL("roles", roleKey, "permissions"),
		rolePermissions{Permissions: permissions}, nil)
}

func (c *roleClient) removeRolePermissions(ctx context.Context, roleKey string,
	permissions []string,
) error {
	return c.api.Do(ctx, http.MethodDelete, c.api.SchemaURL("roles", roleKey, "permissions"),
		rolePermissions{Permissions: permissions}, nil)
}

func (c *roleClient) assignResourceRolePermissions(ctx context.Context, resourceKey,
	roleKey string, permissions []string,
) error {
	return c.api.Do(ctx, http.MethodPost,
		c.api.SchemaURL("resources", resourceKey, "roles", roleKey, "permissions"),
		rolePermissions{Permissions: permissions}, nil)
}

func (c *roleClient) removeResourceRolePermissions(ctx context.Context, resourceKey,
	roleKey string, permissions []string,
) error {
	return c.api.Do(ctx, http.MethodDelete,
		c.api.SchemaURL("resources", resourceKey, "roles", roleKey, "permissions"),
		rolePermissions{Permissions: permissions}, nil)
}
