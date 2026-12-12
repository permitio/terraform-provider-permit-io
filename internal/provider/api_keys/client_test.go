package api_keys

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/apiclient"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/common"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/httpclient"
)

// TestClientRequestsReachTheirRoutes checks that each request the client sends
// reaches the mock's route for it.
func TestClientRequestsReachTheirRoutes(t *testing.T) {
	client := func(url string) apiKeyClient {
		return apiKeyClient{api: apiclient.New(apiclient.Config{
			HTTPClient: httpclient.New("test"), URL: url, Key: mockpermit.APIKey,
			OrganizationID: mockpermit.OrganizationID,
		})}
	}

	mockpermit.CheckHTTPRoutes(t, mockpermit.APIKeys,
		map[string]func(ctx context.Context, url string){
			"api_keys.create (HTTP)": func(ctx context.Context, url string) {
				c := client(url)
				_, _ = c.create(ctx, apiKeyCreate{
					OrganizationID: mockpermit.OrganizationID, ObjectType: objectTypeOrganization,
					AccessLevel: "read",
				})
			},
			"api_keys.read (HTTP)": func(ctx context.Context, url string) {
				c := client(url)
				_, _ = c.read(ctx, mockpermit.ObjectID(1))
			},
			"api_keys.delete (HTTP)": func(ctx context.Context, url string) {
				c := client(url)
				_ = c.delete(ctx, mockpermit.ObjectID(1))
			},
			"api_keys.readProject (HTTP)": func(ctx context.Context, url string) {
				c := client(url)
				_, _ = c.readProject(ctx, mockpermit.ProjectKey)
			},
			"api_keys.readEnvironment (HTTP)": func(ctx context.Context, url string) {
				c := client(url)
				_, _ = c.readEnvironment(ctx, mockpermit.ProjectKey, mockpermit.EnvironmentKey)
			},
			"api_keys.readEnvironmentKey (HTTP)": func(ctx context.Context, url string) {
				c := client(url)
				_, _ = c.readEnvironmentKey(ctx, mockpermit.ProjectKey, mockpermit.EnvironmentKey)
			},
		})
}

// TestCreateErrorDetail checks that a failed create says which API keys can create
// one when the API refuses the provider's key, and nothing more for other errors.
func TestCreateErrorDetail(t *testing.T) {
	const keyHint = "Creating an API key needs a provider API key with the admin access " +
		"level whose scope covers the new key"
	tests := []struct {
		name     string
		err      error
		wantHint bool
	}{
		{
			name: "unauthorized", err: common.NewAPIStatusError(http.StatusUnauthorized, nil, ""),
			wantHint: true,
		},
		{
			name: "forbidden", err: common.NewAPIStatusError(http.StatusForbidden, nil, ""),
			wantHint: true,
		},
		{name: "other status", err: common.NewAPIStatusError(http.StatusBadRequest, nil, "")},
		{name: "not an API answer", err: errors.New("sending the request: refused")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := createErrorDetail("ci", tt.err)

			if !strings.HasPrefix(got, `Unable to create API key "ci": `) {
				t.Errorf("createErrorDetail() = %q, want it to name the API key", got)
			}
			if strings.Contains(got, keyHint) != tt.wantHint {
				t.Errorf("createErrorDetail() = %q, want the hint %q: %t", got, keyHint,
					tt.wantHint)
			}
		})
	}
}
