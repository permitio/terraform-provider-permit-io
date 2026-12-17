package role_derivations

import (
	"context"
	"net/http"

	"github.com/permitio/terraform-provider-permit-io/internal/provider/apiclient"
)

// conditionsClient sends the requests of permitio_role_derivation_conditions
// through apiclient so the resource controls the exact PUT body its tests pin
// ({"no_direct_roles_on_object":true|false}) and decodes only granted_to.when,
// telling a role with no derivation (null granted_to) apart from one left at the
// API's defaults.
type conditionsClient struct {
	api *apiclient.Client
}

// roleURL returns the URL of the role with key roleKey of the resource with key
// resourceKey, followed by segments.
func (c *conditionsClient) roleURL(resourceKey, roleKey string, segments ...string) string {
	return c.api.SchemaURL(append([]string{"resources", resourceKey, "roles", roleKey},
		segments...)...)
}

// readConditions returns the conditions of the derivations that grant the role
// with key roleKey of the resource with key resourceKey, or nil when no derivation
// has granted the role.
func (c *conditionsClient) readConditions(ctx context.Context, resourceKey, roleKey string) (
	*DerivationSettings, error,
) {
	var role DerivedRoleRead
	err := c.api.Do(ctx, http.MethodGet, c.roleURL(resourceKey, roleKey), nil, &role)
	if err != nil {
		return nil, err
	}
	return role.settings(), nil
}

// putConditions sets the conditions of the derivations that grant the role with
// key roleKey of the resource with key resourceKey, and returns them as the API
// returned them.
func (c *conditionsClient) putConditions(ctx context.Context, resourceKey, roleKey string,
	settings DerivationSettings,
) (DerivationSettings, error) {
	var set DerivationSettings
	url := c.roleURL(resourceKey, roleKey, "implicit_grants", "conditions")
	if err := c.api.Do(ctx, http.MethodPut, url, settings, &set); err != nil {
		return DerivationSettings{}, err
	}
	return set, nil
}
