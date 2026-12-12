package groups

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/apiclient"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/httpclient"
)

// TestClientRequestsReachTheirRoutes checks that each request the client sends
// reaches the mock's route for it.
func TestClientRequestsReachTheirRoutes(t *testing.T) {
	client := func(url string) groupClient {
		return groupClient{api: apiclient.New(apiclient.Config{
			HTTPClient: httpclient.New("test"), URL: url, Key: mockpermit.APIKey,
			ProjectID: mockpermit.ProjectID, EnvironmentID: mockpermit.EnvironmentID,
		})}
	}

	mockpermit.CheckHTTPRoutes(t, mockpermit.Groups,
		map[string]func(ctx context.Context, url string){
			"groups.create (HTTP)": func(ctx context.Context, url string) {
				c := client(url)
				_ = c.create(ctx, groupCreate{Key: "engineering", Tenant: "acme",
					ResourceType: "group"})
			},
			"groups.read (HTTP)": func(ctx context.Context, url string) {
				c := client(url)
				_, _ = c.read(ctx, "team", "engineering")
			},
			"groups.delete (HTTP)": func(ctx context.Context, url string) {
				c := client(url)
				_ = c.delete(ctx, "team", "engineering")
			},
			"groups.tenantKey (HTTP)": func(ctx context.Context, url string) {
				c := client(url)
				_, _ = c.tenantKey(ctx, "acme")
			},
		})
}

// TestReadResourceTypeDefaultsToGroup checks that an answer without a resource
// type, or with an empty one, is a group of the API's default type.
func TestReadResourceTypeDefaultsToGroup(t *testing.T) {
	empty, team := "", "team"
	tests := []struct {
		name string
		read groupRead
		want string
	}{
		{"missing", groupRead{}, "group"},
		{"empty", groupRead{ResourceType: &empty}, "group"},
		{"set", groupRead{ResourceType: &team}, "team"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.read.resourceType(); got != tt.want {
				t.Errorf("resourceType() = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestTenantKeyNeedsAKey checks that a tenant read answered without a key fails,
// rather than giving the group an empty tenant.
func TestTenantKeyNeedsAKey(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id": "`+mockpermit.ObjectID(1)+`"}`)
	}))
	t.Cleanup(server.Close)
	client := groupClient{api: apiclient.New(apiclient.Config{
		HTTPClient: server.Client(), URL: server.URL, Key: mockpermit.APIKey,
		ProjectID: mockpermit.ProjectID, EnvironmentID: mockpermit.EnvironmentID,
	})}

	key, err := client.tenantKey(t.Context(), mockpermit.ObjectID(1))

	if err == nil || err.Error() != "the API answered without the tenant's key" {
		t.Errorf("tenantKey() = %q, %v, want the error for a missing key", key, err)
	}
}
