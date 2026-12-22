package role_derivations

import (
	"context"

	"github.com/permitio/permit-golang/v2/models"
)

// readConditions returns the conditions of the derivations that grant the role
// with key roleKey of the resource with key resourceKey, or nil when no derivation
// has granted the role.
func (c *apiClient) readConditions(ctx context.Context, resourceKey, roleKey string) (
	*models.DerivationSettings, error,
) {
	role, err := c.client.ResourceRoles.Get(ctx, resourceKey, roleKey)
	if err != nil {
		return nil, err
	}
	return derivationSettings(role.GrantedTo), nil
}

// putConditions sets the conditions of the derivations that grant the role with
// key roleKey of the resource with key resourceKey, and returns them as the API
// returned them.
func (c *apiClient) putConditions(ctx context.Context, resourceKey, roleKey string,
	settings models.DerivationSettings,
) (*models.DerivationSettings, error) {
	return c.client.ImplicitGrants.UpdateConditions(ctx, resourceKey, roleKey, settings)
}
