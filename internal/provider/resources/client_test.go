package resources

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/permitio/permit-golang/pkg/config"
	"github.com/permitio/permit-golang/pkg/models"
	"github.com/permitio/permit-golang/pkg/permit"
	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/common"
)

// TestResourceReadNamesAnUnnamedActionByItsKey reads a resource whose action the
// API returns without a name, which the API allows, and checks that Read names
// the action by its key, as Update does, instead of crashing the provider.
func TestResourceReadNamesAnUnnamedActionByItsKey(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Resources)
	sdk := permit.NewPermit(config.NewConfigBuilder(mockpermit.APIKey).WithApiUrl(m.URL).Build())
	_, err := sdk.Api.Resources.Create(t.Context(), models.ResourceCreate{
		Key:  "document",
		Name: "Document",
		Actions: map[string]models.ActionBlockEditable{
			"read":  {},
			"write": {Name: new("Write")},
		},
	})
	if err != nil {
		t.Fatalf("creating the resource: %v", err)
	}
	client := ResourceClient{client: sdk}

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
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "GET /v2/api-key/scope":
			_, _ = io.WriteString(w,
				`{"organization_id":"org","project_id":"proj","environment_id":"env"}`)
		case "POST /v2/schema/proj/env/resources":
			_, _ = io.WriteString(w, `{"key":"document","id":"res-1","name":"Document"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	sdkConfig := config.NewConfigBuilder("test-key").WithApiUrl(server.URL).Build()
	client := ResourceClient{client: permit.NewPermit(sdkConfig)}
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
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "GET /v2/api-key/scope":
			_, _ = io.WriteString(w,
				`{"organization_id":"org","project_id":"proj","environment_id":"env"}`)
		case "PATCH /v2/schema/proj/env/resources/document":
			_, _ = io.WriteString(w, `{"key":"document","id":"res-1","name":"Document"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	sdkConfig := config.NewConfigBuilder("test-key").WithApiUrl(server.URL).Build()
	client := ResourceClient{client: permit.NewPermit(sdkConfig)}
	plan := ResourceModel{
		Key:  types.StringValue("document"),
		Name: types.StringValue("Document"),
		Actions: map[string]actionsModel{
			"read":  {Id: types.StringValue("act-1"), Name: types.StringValue("Read")},
			"write": {Id: types.StringUnknown(), Name: types.StringValue("Write")},
		},
	}

	err := client.ResourceUpdate(t.Context(), &plan, nil)

	if err == nil || !strings.Contains(err.Error(), `update of resource "document" with no actions`) {
		t.Errorf("ResourceUpdate = %v, want an error that the answer has no actions", err)
	}
}

// TestResourceReadUnreadableAttributeType answers the client's Read with a resource
// and checks that only a resource with an attribute of a type the SDK cannot
// decode, object or object_array, gets the error that names the attribute and the
// known issue; any other failure to decode the answer keeps the SDK's error.
func TestResourceReadUnreadableAttributeType(t *testing.T) {
	const knownIssue = `its attribute "profile" has type %q in Permit, which this version ` +
		`of the provider cannot read yet (known issue K1 in the provider's version 1 ` +
		`upgrade guide). Manage this resource outside Terraform: remove it from the ` +
		`configuration, and from the state with terraform state rm if the state holds it`
	cases := map[string]struct {
		attributeType string
		createdAt     string
		want          string
	}{
		"object": {
			attributeType: "object", createdAt: "2026-01-01T00:00:00Z",
			want: fmt.Sprintf(knownIssue, "object"),
		},
		"object_array": {
			attributeType: "object_array", createdAt: "2026-01-01T00:00:00Z",
			want: fmt.Sprintf(knownIssue, "object_array"),
		},
		"another decoding failure": {
			attributeType: "string", createdAt: "yesterday",
			want: `ErrorCode: UnexpectedError, ErrorType: general_error, Message: ` +
				`parsing time "yesterday" as "2006-01-02T15:04:05Z07:00": ` +
				`cannot parse "yesterday" as "2006"`,
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(
				func(w http.ResponseWriter, _ *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					_, _ = fmt.Fprintf(w, `{"key": "document", "id": "1", "name": "Document", `+
						`"organization_id": "3", "project_id": "4", "environment_id": "5", `+
						`"created_at": %q, "updated_at": "2026-01-01T00:00:00Z", `+
						`"actions": {"read": {"id": "6", "name": "Read"}}, `+
						`"attributes": {"profile": {"id": "7", "type": %q}}}`,
						c.createdAt, c.attributeType)
				}))
			defer server.Close()
			client := ResourceClient{client: permit.NewPermit(
				config.NewConfigBuilder(mockpermit.APIKey).
					WithApiUrl(server.URL).
					WithContext(config.NewPermitContext(config.EnvironmentAPIKeyLevel,
						mockpermit.ProjectID, mockpermit.EnvironmentID)).
					Build())}

			_, err := client.ResourceRead(t.Context(),
				ResourceModel{Key: types.StringValue("document")})

			if err == nil || err.Error() != c.want {
				t.Errorf("ResourceRead error = %v, want %q", err, c.want)
			}
			if common.IsNotFoundErr(err) {
				t.Errorf("IsNotFoundErr(%v) = true, want false", err)
			}
		})
	}
}
