package relations

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/apiclient"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/httpclient"
)

// TestClientRequestsReachTheirRoutes checks that each request the client builds
// itself reaches the mock's route for it.
func TestClientRequestsReachTheirRoutes(t *testing.T) {
	plan := relationModel{
		Key:             types.StringValue("owner"),
		Name:            types.StringValue("Owner"),
		Description:     types.StringNull(),
		ObjectResource:  types.StringValue("document"),
		SubjectResource: types.StringValue("folder"),
	}
	client := func(url string) *relationClient {
		return &relationClient{api: apiclient.New(apiclient.Config{
			HTTPClient: httpclient.New("test"), URL: url, Key: mockpermit.APIKey,
			ProjectID: mockpermit.ProjectID, EnvironmentID: mockpermit.EnvironmentID,
		})}
	}
	mockpermit.CheckHTTPRoutes(t, mockpermit.ResourceRelations,
		map[string]func(ctx context.Context, url string){
			"relations.Create (HTTP)": func(ctx context.Context, url string) {
				_, _ = client(url).Create(ctx, plan)
			},
			"relations.Read (HTTP)": func(ctx context.Context, url string) {
				_, _ = client(url).Read(ctx, "document", "owner", types.StringNull())
			},
		})
}
