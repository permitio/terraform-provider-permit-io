package resources

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/apiclient"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/common"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/httpclient"
)

// testClient returns a client that sends its requests to the API at url.
func testClient(url string) ResourceClient {
	return ResourceClient{api: apiclient.New(apiclient.Config{
		HTTPClient: httpclient.New("test"), URL: url, Key: mockpermit.APIKey,
		ProjectID: mockpermit.ProjectID, EnvironmentID: mockpermit.EnvironmentID,
	})}
}

// TestResourceHTTPRoutes checks that each request the client builds itself is the
// request that the mock's route for it serves.
func TestResourceHTTPRoutes(t *testing.T) {
	model := ResourceModel{
		Key:     types.StringValue("x"),
		Name:    types.StringValue("x"),
		Actions: map[string]actionsModel{"read": {Name: types.StringValue("Read")}},
	}

	mockpermit.CheckHTTPRoutes(t, mockpermit.Resources,
		map[string]func(ctx context.Context, url string){
			"resources.ResourceCreate (HTTP)": func(ctx context.Context, url string) {
				c := testClient(url)
				plan := model
				_ = c.ResourceCreate(ctx, &plan)
			},
			"resources.ResourceRead (HTTP)": func(ctx context.Context, url string) {
				c := testClient(url)
				_, _ = c.ResourceRead(ctx, model)
			},
			"resources.ResourceUpdate (HTTP)": func(ctx context.Context, url string) {
				c := testClient(url)
				plan := model
				_ = c.ResourceUpdate(ctx, &plan, ResourceModel{})
			},
		})
}

// serveResource starts a server that answers every request with the resource
// body, and returns a client that sends its requests to it.
func serveResource(t *testing.T, body string) ResourceClient {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(server.Close)
	return testClient(server.URL)
}

// TestResourceReadNamesAnUnnamedActionByItsKey reads a resource whose action the
// API returns without a name, which the API allows, and checks that Read names
// the action by its key, as Update does, instead of crashing the provider.
func TestResourceReadNamesAnUnnamedActionByItsKey(t *testing.T) {
	client := serveResource(t, `{"key": "document", "id": "1", "name": "Document", `+
		`"actions": {"read": {"id": "2"}, "write": {"id": "3", "name": "Write"}}}`)

	state, err := client.ResourceRead(t.Context(),
		ResourceModel{Key: types.StringValue("document")})

	if err != nil {
		t.Fatalf("ResourceRead: %v", err)
	}
	for key, want := range map[string]string{"read": "read", "write": "Write"} {
		if got := state.Actions[key].Name; got != types.StringValue(want) {
			t.Errorf("action %s: name = %v, want %q", key, got, want)
		}
	}
}

// TestResourceCreateFailsWhenTheAnswerHasNoActions answers the create of a resource
// with a resource that has no actions, and checks that Create reports it instead
// of leaving the planned actions, whose IDs are unknown, in the state.
func TestResourceCreateFailsWhenTheAnswerHasNoActions(t *testing.T) {
	client := serveResource(t, `{"key":"document","id":"res-1","name":"Document"}`)
	plan := ResourceModel{
		Key:  types.StringValue("document"),
		Name: types.StringValue("Document"),
		Actions: map[string]actionsModel{
			"read": {Id: types.StringUnknown(), Name: types.StringValue("Read")},
		},
	}

	err := client.ResourceCreate(t.Context(), &plan)

	if err == nil || !strings.Contains(err.Error(), `resource "document" with no actions`) {
		t.Errorf("ResourceCreate = %v, want an error that the answer has no actions", err)
	}
}

// TestResourceUpdateFailsWhenTheAnswerHasNoActions answers the update of a resource
// with a resource that has no actions, and checks that Update reports it, as Create
// does, instead of keeping the planned actions, whose IDs can be unknown, in the
// state.
func TestResourceUpdateFailsWhenTheAnswerHasNoActions(t *testing.T) {
	client := serveResource(t, `{"key":"document","id":"res-1","name":"Document"}`)
	plan := ResourceModel{
		Key:  types.StringValue("document"),
		Name: types.StringValue("Document"),
		Actions: map[string]actionsModel{
			"read":  {Id: types.StringValue("act-1"), Name: types.StringValue("Read")},
			"write": {Id: types.StringUnknown(), Name: types.StringValue("Write")},
		},
	}

	err := client.ResourceUpdate(t.Context(), &plan, ResourceModel{})

	if err == nil || !strings.Contains(err.Error(), `update of resource "document" with no actions`) {
		t.Errorf("ResourceUpdate = %v, want an error that the answer has no actions", err)
	}
}

// TestResourceReadAttributeTypes answers the client's Read with a resource that has
// an attribute of each type Permit has, and checks that Read returns each type.
func TestResourceReadAttributeTypes(t *testing.T) {
	for _, attributeType := range common.AttributeTypes {
		t.Run(attributeType, func(t *testing.T) {
			client := serveResource(t, fmt.Sprintf(`{"key": "document", "id": "1", `+
				`"name": "Document", "created_at": "2026-01-01T00:00:00Z", `+
				`"updated_at": "2026-01-01T00:00:00Z", `+
				`"actions": {"read": {"id": "6", "name": "Read"}}, `+
				`"attributes": {"profile": {"id": "7", "type": %q}}}`, attributeType))

			state, err := client.ResourceRead(t.Context(),
				ResourceModel{Key: types.StringValue("document")})

			if err != nil {
				t.Fatalf("ResourceRead: %v", err)
			}
			if got := state.Attributes["profile"].Type; got != types.StringValue(attributeType) {
				t.Errorf("attribute type = %v, want %q", got, attributeType)
			}
		})
	}
}

// TestResourceReadDecodingFailure answers the client's Read with a resource that
// has a timestamp the client cannot parse, and checks that Read fails with the
// decoding error, which is not a not-found error.
func TestResourceReadDecodingFailure(t *testing.T) {
	client := serveResource(t, `{"key": "document", "id": "1", "name": "Document", `+
		`"created_at": "yesterday", "actions": {"read": {"id": "6", "name": "Read"}}}`)

	_, err := client.ResourceRead(t.Context(), ResourceModel{Key: types.StringValue("document")})

	const want = `decoding the answer to GET /v2/schema/` + mockpermit.ProjectID + `/` +
		mockpermit.EnvironmentID + `/resources/document: parsing time "yesterday" as ` +
		`"2006-01-02T15:04:05Z07:00": cannot parse "yesterday" as "2006"`
	if err == nil || err.Error() != want {
		t.Errorf("ResourceRead error = %v, want %q", err, want)
	}
	if common.IsNotFoundErr(err) {
		t.Errorf("IsNotFoundErr(%v) = true, want false", err)
	}
}
