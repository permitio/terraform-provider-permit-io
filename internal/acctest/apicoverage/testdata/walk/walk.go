// Package walk has a call of each kind TestWalkPackage checks: a method of the SDK
// client's service called directly, one used as a method value, a request built
// with net/http, and apiclient's requests: called, and Do used as a method value.
package walk

import (
	"context"
	"net/http"

	permit "github.com/permitio/permit-golang/v2"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/apiclient"
)

func read(ctx context.Context, c *permit.Client) error {
	_, err := c.Tenants.Get(ctx, "tenant")
	return err
}

func remove(ctx context.Context, c *permit.Client) error {
	deleteRelation := c.ResourceRelations.Delete
	return deleteRelation(ctx, "resource", "relation")
}

func send(ctx context.Context) (*http.Request, error) {
	return http.NewRequestWithContext(ctx, http.MethodGet, "http://localhost/v2/things", nil)
}

func listThings(ctx context.Context, c *apiclient.Client) error {
	var things []string
	if err := c.Do(ctx, http.MethodGet, c.FactsURL("things"), nil, &things); err != nil {
		return err
	}
	list := apiclient.List{URL: c.FactsURL("things"), PerPage: 100, MaxPages: 10}
	_, err := apiclient.WalkPages(ctx, c, list, func(string) bool { return false })
	return err
}

func sendLater(c *apiclient.Client) func(context.Context, string, string, any, any) error {
	return c.Do
}

// wait calls a service method the SDK's operation map does not list, which the walk
// reports because the requests it sends cannot be told.
func wait(c *permit.Client) {
	_ = c.RoleAssignments.WaitForSync(0)
}
