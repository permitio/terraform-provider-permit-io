package resource_action_groups

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework-jsontypes/jsontypes"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/apiclient"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/httpclient"
)

// TestClientRequestsReachTheirRoutes checks that each request the client sends
// reaches the mock's route for it.
func TestClientRequestsReachTheirRoutes(t *testing.T) {
	model := actionGroupModel{
		Resource:   types.StringValue("document"),
		Key:        types.StringValue("editors"),
		Name:       types.StringValue("Editors"),
		Actions:    types.SetValueMust(types.StringType, nil),
		Attributes: jsontypes.NewNormalizedNull(),
	}
	client := func(url string) actionGroupClient {
		return actionGroupClient{api: apiclient.New(apiclient.Config{
			HTTPClient: httpclient.New("test"), URL: url, Key: mockpermit.APIKey,
			ProjectID: mockpermit.ProjectID, EnvironmentID: mockpermit.EnvironmentID,
		})}
	}

	mockpermit.CheckHTTPRoutes(t, mockpermit.ResourceActionGroups,
		map[string]func(ctx context.Context, url string){
			"resource_action_groups.create (HTTP)": func(ctx context.Context, url string) {
				c := client(url)
				_, _ = c.create(ctx, model)
			},
			"resource_action_groups.read (HTTP)": func(ctx context.Context, url string) {
				c := client(url)
				_, _ = c.read(ctx, "document", "editors", model.Attributes)
			},
			"resource_action_groups.update (HTTP)": func(ctx context.Context, url string) {
				c := client(url)
				_, _ = c.update(ctx, model)
			},
			"resource_action_groups.delete (HTTP)": func(ctx context.Context, url string) {
				c := client(url)
				_ = c.delete(ctx, "document", "editors")
			},
		})
}

// TestRequestFieldsRejectsAttributesThatAreNotAnObject checks that the client fails
// before it sends a request when the attributes are not a JSON object, which the
// schema's validator otherwise stops at plan time.
func TestRequestFieldsRejectsAttributesThatAreNotAnObject(t *testing.T) {
	model := actionGroupModel{
		Actions:    types.SetValueMust(types.StringType, nil),
		Attributes: jsontypes.NewNormalizedValue(`[1]`),
	}

	_, _, err := requestFields(t.Context(), model)

	if err == nil {
		t.Fatal("requestFields() succeeded, want an error for attributes [1]")
	}
}
