package relations

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/apiclient"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/httpclient"
)

// TestClientRequestsReachTheirRoutes checks that the create request, which the
// client builds itself, reaches the mock's route for it.
func TestClientRequestsReachTheirRoutes(t *testing.T) {
	plan := relationModel{
		Key:             types.StringValue("owner"),
		Name:            types.StringValue("Owner"),
		Description:     types.StringNull(),
		ObjectResource:  types.StringValue("document"),
		SubjectResource: types.StringValue("folder"),
	}
	mockpermit.CheckHTTPRoutes(t, mockpermit.ResourceRelations,
		map[string]func(ctx context.Context, url string){
			"relations.Create (HTTP)": func(ctx context.Context, url string) {
				c := relationClient{api: apiclient.New(apiclient.Config{
					HTTPClient: httpclient.New("test"), URL: url, Key: mockpermit.APIKey,
					ProjectID: mockpermit.ProjectID, EnvironmentID: mockpermit.EnvironmentID,
				})}
				_, _ = c.Create(ctx, plan)
			},
		})
}
