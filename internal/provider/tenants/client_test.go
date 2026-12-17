package tenants

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework-jsontypes/jsontypes"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/apiclient"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/httpclient"
)

// TestClientRequestsReachTheirRoutes checks that each request the client builds
// itself reaches the mock's route for it.
func TestClientRequestsReachTheirRoutes(t *testing.T) {
	plan := tenantModel{
		Key:         types.StringValue("acme"),
		Name:        types.StringValue("Acme"),
		Description: types.StringNull(),
		Attributes:  jsontypes.NewNormalizedNull(),
	}
	client := func(url string) *tenantClient {
		return &tenantClient{api: apiclient.New(apiclient.Config{
			HTTPClient: httpclient.New("test"), URL: url, Key: mockpermit.APIKey,
			ProjectID: mockpermit.ProjectID, EnvironmentID: mockpermit.EnvironmentID,
		})}
	}
	mockpermit.CheckHTTPRoutes(t, mockpermit.Tenants,
		map[string]func(ctx context.Context, url string){
			"tenants.Create (HTTP)": func(ctx context.Context, url string) {
				_, _ = client(url).Create(ctx, plan)
			},
			"tenants.Read (HTTP)": func(ctx context.Context, url string) {
				_, _ = client(url).Read(ctx, plan)
			},
			"tenants.Update (HTTP)": func(ctx context.Context, url string) {
				_, _ = client(url).Update(ctx, plan)
			},
		})
}
