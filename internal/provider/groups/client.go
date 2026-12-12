package groups

import (
	"context"
	"errors"
	"net/http"

	"github.com/permitio/terraform-provider-permit-io/internal/provider/apiclient"
)

// groupClient sends the group requests through apiclient: the SDK has no groups
// API.
type groupClient struct {
	api *apiclient.Client
}

// create creates the group in body. The API answers without the group's ID.
func (c *groupClient) create(ctx context.Context, body groupCreate) error {
	return c.api.Do(ctx, http.MethodPost, c.api.SchemaURL("groups"), body, nil)
}

// read returns the group of resource type resourceType with key key.
func (c *groupClient) read(ctx context.Context, resourceType, key string) (groupRead, error) {
	var group groupRead
	err := c.api.Do(ctx, http.MethodGet,
		c.api.SchemaURL("groups", "direct", groupIdent(resourceType, key)), nil, &group)
	return group, err
}

// delete deletes the group of resource type resourceType with key key, with its
// members and its links to other groups.
func (c *groupClient) delete(ctx context.Context, resourceType, key string) error {
	return c.api.Do(ctx, http.MethodDelete,
		c.api.SchemaURL("groups", groupIdent(resourceType, key)), nil, nil)
}

// groupIdent names a group in a request path as "resource_type:key". The API takes
// a key alone as a group of the resource type group, so the path always names the
// type.
func groupIdent(resourceType, key string) string {
	return resourceType + ":" + key
}

// tenantKey returns the key of the tenant with key or ID keyOrID.
func (c *groupClient) tenantKey(ctx context.Context, keyOrID string) (string, error) {
	var tenant struct {
		Key string `json:"key"`
	}
	err := c.api.Do(ctx, http.MethodGet, c.api.FactsURL("tenants", keyOrID), nil, &tenant)
	if err != nil {
		return "", err
	}
	if tenant.Key == "" {
		return "", errors.New("the API answered without the tenant's key")
	}
	return tenant.Key, nil
}
