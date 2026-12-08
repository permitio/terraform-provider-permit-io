// Package walk has a call of each kind TestWalkPackage checks: an SDK Api method
// called directly, one used as a method value, an SDK method outside the Api that
// calls Api methods, one called through an interface, one that sends requests of
// its own with net/http, an operation of the SDK's generated client with its
// request's Execute, an SDK function outside the Api that calls the generated
// client, and a request built with net/http.
package walk

import (
	"context"
	"net/http"

	"github.com/permitio/permit-golang/pkg/config"
	"github.com/permitio/permit-golang/pkg/enforcement"
	"github.com/permitio/permit-golang/pkg/models"
	"github.com/permitio/permit-golang/pkg/openapi"
	"github.com/permitio/permit-golang/pkg/permit"
)

func read(ctx context.Context, c *permit.Client) error {
	_, err := c.Api.Tenants.Get(ctx, "tenant")
	return err
}

func remove(ctx context.Context, c *permit.Client) error {
	deleteRelation := c.Api.ResourceRelations.Delete
	return deleteRelation(ctx, "resource", "relation")
}

func send(ctx context.Context) (*http.Request, error) {
	return http.NewRequestWithContext(ctx, http.MethodGet, "http://localhost/v2/things", nil)
}

func syncUser(ctx context.Context, c *permit.Client) error {
	_, err := c.SyncUser(ctx, models.UserCreate{Key: "user"})
	return err
}

func syncThrough(ctx context.Context, c permit.PermitInterface) error {
	_, err := c.SyncUser(ctx, models.UserCreate{Key: "user"})
	return err
}

func check(c *permit.Client) (bool, error) {
	return c.Check(enforcement.User{Key: "user"}, "read", enforcement.Resource{Type: "doc"})
}

func scope(ctx context.Context, client *openapi.APIClient) error {
	_, _, err := client.APIKeysApi.GetApiKeyScope(ctx).Execute()
	return err
}

func scopeContext(ctx context.Context, client *openapi.APIClient) error {
	_, err := config.PermitContextFactory(ctx, client, "", "", false)
	return err
}
