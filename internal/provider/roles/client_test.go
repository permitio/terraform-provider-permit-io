package roles

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework-jsontypes/jsontypes"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/apiclient"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/httpclient"
)

// testClient returns a client that sends its requests to the API at url.
func testClient(url string) roleClient {
	return roleClient{api: apiclient.New(apiclient.Config{
		HTTPClient: httpclient.New("test"), URL: url, Key: mockpermit.APIKey,
		ProjectID: mockpermit.ProjectID, EnvironmentID: mockpermit.EnvironmentID,
	})}
}

// TestRoleHTTPRoutes checks that each request the client builds itself is the
// request that the mock's route for it serves.
func TestRoleHTTPRoutes(t *testing.T) {
	body := roleUpdate{Name: "x"}
	permissions := []string{"x:read"}
	mockpermit.CheckHTTPRoutes(t, mockpermit.Roles,
		map[string]func(ctx context.Context, url string){
			"roles.createRole (HTTP)": func(ctx context.Context, url string) {
				c := testClient(url)
				_, _ = c.createRole(ctx, roleCreate{Key: "x", Name: "x"})
			},
			"roles.readRole (HTTP)": func(ctx context.Context, url string) {
				c := testClient(url)
				_, _ = c.readRole(ctx, "x")
			},
			"roles.updateRole (HTTP)": func(ctx context.Context, url string) {
				c := testClient(url)
				_ = c.updateRole(ctx, "x", body)
			},
			"roles.assignRolePermissions (HTTP)": func(ctx context.Context, url string) {
				c := testClient(url)
				_ = c.assignRolePermissions(ctx, "x", permissions)
			},
			"roles.removeRolePermissions (HTTP)": func(ctx context.Context, url string) {
				c := testClient(url)
				_ = c.removeRolePermissions(ctx, "x", permissions)
			},
		})
	mockpermit.CheckHTTPRoutes(t, mockpermit.ResourceRoles,
		map[string]func(ctx context.Context, url string){
			"roles.createResourceRole (HTTP)": func(ctx context.Context, url string) {
				c := testClient(url)
				_, _ = c.createResourceRole(ctx, "x", roleCreate{Key: "x", Name: "x"})
			},
			"roles.readResourceRole (HTTP)": func(ctx context.Context, url string) {
				c := testClient(url)
				_, _ = c.readResourceRole(ctx, "x", "x")
			},
			"roles.updateResourceRole (HTTP)": func(ctx context.Context, url string) {
				c := testClient(url)
				_ = c.updateResourceRole(ctx, "x", "x", body)
			},
			"roles.assignResourceRolePermissions (HTTP)": func(ctx context.Context,
				url string,
			) {
				c := testClient(url)
				_ = c.assignResourceRolePermissions(ctx, "x", "x", []string{"read"})
			},
			"roles.removeResourceRolePermissions (HTTP)": func(ctx context.Context,
				url string,
			) {
				c := testClient(url)
				_ = c.removeResourceRolePermissions(ctx, "x", "x", []string{"read"})
			},
		})
}

// serveRole starts a server that answers every request with body, and returns a
// client that sends its requests to it.
func serveRole(t *testing.T, body string) roleClient {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(server.Close)
	return testClient(server.URL)
}

// TestRoleReadAttributeValues checks that a role whose attributes hold values other
// than strings, which the SDK cannot decode, reads into the model, and that
// attributes the API answers with as null or {} read as null when the prior state
// has none.
func TestRoleReadAttributeValues(t *testing.T) {
	for _, tt := range []struct {
		name, attributes, want string
	}{
		{"mixed", `{"level": 3, "tags": ["a"], "admin": true, "team": {"id": 7}}`,
			`{"admin":true,"level":3,"tags":["a"],"team":{"id":7}}`},
		{"null", `null`, ""},
		{"empty", `{}`, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c := serveRole(t, `{"id": "r", "key": "admin", "name": "Admin",
				"permissions": ["document:read"], "extends": [],
				"attributes": `+tt.attributes+`,
				"organization_id": "o", "project_id": "p", "environment_id": "e",
				"created_at": "2026-01-02T03:04:05Z", "updated_at": "2026-01-02T03:04:05Z"}`)
			got, err := c.Read(t.Context(), roleModel{
				Key: types.StringValue("admin"), Attributes: jsontypes.NewNormalizedNull(),
			})
			if err != nil {
				t.Fatalf("Read: %v", err)
			}
			if tt.want == "" {
				if !got.Attributes.IsNull() {
					t.Errorf("attributes = %s, want null", got.Attributes)
				}
				return
			}
			if got.Attributes.ValueString() != tt.want {
				t.Errorf("attributes = %s, want %s", got.Attributes.ValueString(), tt.want)
			}
		})
	}
}

// TestRoleReadDecodingFailure checks that an answer the client cannot decode
// fails the read with an error that says so.
func TestRoleReadDecodingFailure(t *testing.T) {
	c := serveRole(t, `{"key": "admin", "attributes": "gold"}`)
	_, err := c.Read(t.Context(), roleModel{Key: types.StringValue("admin")})
	if err == nil || !strings.Contains(err.Error(), "decoding the answer") {
		t.Errorf("Read = %v, want a decoding error", err)
	}
}
