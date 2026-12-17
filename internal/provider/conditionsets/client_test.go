package conditionsets

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework-jsontypes/jsontypes"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/permitio/permit-golang/v2/models"
	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/apiclient"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/httpclient"
)

// testClient returns a client that sends its requests to the API at url.
func testClient(url string) ConditionSetClient {
	return ConditionSetClient{api: apiclient.New(apiclient.Config{
		HTTPClient: httpclient.New("test"), URL: url, Key: mockpermit.APIKey,
		ProjectID: mockpermit.ProjectID, EnvironmentID: mockpermit.EnvironmentID,
	})}
}

// TestConditionSetHTTPRoutes checks that each request the client builds itself is
// the request that the mock's route for it serves.
func TestConditionSetHTTPRoutes(t *testing.T) {
	model := ConditionSetModel{userSetModel: userSetModel{
		Key:        types.StringValue("x"),
		Name:       types.StringValue("x"),
		Conditions: jsontypes.NewNormalizedValue(`{"allOf": []}`),
	}}

	mockpermit.CheckHTTPRoutes(t, mockpermit.ConditionSets,
		map[string]func(ctx context.Context, url string){
			"conditionsets.Create (HTTP)": func(ctx context.Context, url string) {
				c := testClient(url)
				plan := model
				_ = c.Create(ctx, models.ConditionSetTypeUserSet, &plan)
			},
			"conditionsets.get (HTTP)": func(ctx context.Context, url string) {
				c := testClient(url)
				_, _ = c.get(ctx, "x")
			},
			"conditionsets.Update (HTTP)": func(ctx context.Context, url string) {
				c := testClient(url)
				plan := model
				_ = c.Update(ctx, &plan, types.StringNull())
			},
		})
}
