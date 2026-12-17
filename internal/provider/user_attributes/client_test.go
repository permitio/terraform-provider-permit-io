package user_attributes

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
	permit "github.com/permitio/permit-golang/v2"
	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/apiclient"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/common"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/httpclient"
)

// TestErrorsRedactCredentials answers each call of the client, which the resource
// and the data source make, with an error answer that echoes the API key and other
// credentials, and checks that the diagnostic the resource and the data source make
// of each error shows the answer with every credential redacted. The create, read
// and update requests go through the provider's own client, which redacts the
// answer; the delete goes through the SDK, which redacts its own error.
func TestErrorsRedactCredentials(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, mockpermit.CredentialsBody)
	}))
	defer server.Close()
	// As the provider's Configure does with its API key, until the test ends.
	t.Cleanup(common.ReplaceRedactedAPIKeys(mockpermit.APIKey))
	client := testClient(t, server.URL)
	plan := userAttributeModel{
		Key:         types.StringValue("tier"),
		Type:        types.StringValue("string"),
		Description: types.StringValue("The user's tier"),
	}
	calls := []struct {
		operation string
		call      func(ctx context.Context) error
	}{
		{"create", func(ctx context.Context) error {
			_, err := client.Create(ctx, plan)
			return err
		}},
		{"read", func(ctx context.Context) error {
			_, err := client.Read(ctx, "tier")
			return err
		}},
		{"update", func(ctx context.Context) error {
			_, err := client.Update(ctx, "tier", plan)
			return err
		}},
		{"delete", func(ctx context.Context) error { return client.Delete(ctx, "tier") }},
	}

	for _, c := range calls {
		t.Run(c.operation, func(t *testing.T) {
			err := c.call(t.Context())

			detail := common.APIErrorDetail(c.operation, "user attribute", "tier", err)
			want := "Unable to " + c.operation + ` user attribute "tier": 400 Bad Request: ` +
				mockpermit.RedactedCredentialsBody
			if detail != want {
				t.Errorf("APIErrorDetail =\n%q, want\n%q", detail, want)
			}
		})
	}
}

// TestReadAttributeTypes answers the client's Read with a user attribute of each
// type Permit has, and checks that Read returns the type.
func TestReadAttributeTypes(t *testing.T) {
	for _, attributeType := range common.AttributeTypes {
		t.Run(attributeType, func(t *testing.T) {
			client := serveAttribute(t, attributeType, "2026-01-01T00:00:00Z")

			got, err := client.Read(t.Context(), "profile")

			if err != nil {
				t.Fatalf("Read: %v", err)
			}
			if got.Type != types.StringValue(attributeType) {
				t.Errorf("type = %v, want %q", got.Type, attributeType)
			}
		})
	}
}

// TestReadDecodingFailure answers the client's Read with a user attribute that has
// a timestamp the client cannot parse, and checks that Read fails with the decoding
// error, which is not a not-found error.
func TestReadDecodingFailure(t *testing.T) {
	client := serveAttribute(t, "string", "yesterday")

	_, err := client.Read(t.Context(), "profile")

	const want = `decoding the answer to GET /v2/schema/` + mockpermit.ProjectID + `/` +
		mockpermit.EnvironmentID + `/resources/__user/attributes/profile: parsing time ` +
		`"yesterday" as "2006-01-02T15:04:05Z07:00": cannot parse "yesterday" as "2006"`
	if err == nil || err.Error() != want {
		t.Errorf("Read error = %v, want %q", err, want)
	}
	if common.IsNotFoundErr(err) {
		t.Errorf("IsNotFoundErr(%v) = true, want false", err)
	}
}

// serveAttribute starts a server that answers every request with the user
// attribute "profile" of attributeType, created at createdAt, and returns a client
// that sends its requests to it.
func serveAttribute(t *testing.T, attributeType, createdAt string) userAttributesClient {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"key": "profile", "type": %q, "id": "1", `+
			`"resource_id": "2", "resource_key": "__user", "organization_id": "3", `+
			`"project_id": "4", "environment_id": "5", "created_at": %q, `+
			`"updated_at": "2026-01-01T00:00:00Z"}`, attributeType, createdAt)
	}))
	t.Cleanup(server.Close)
	return testClient(t, server.URL)
}

// testClient returns a client that sends its requests to the API at url.
func testClient(t *testing.T, url string) userAttributesClient {
	t.Helper()
	client, err := permit.New(
		permit.WithAPIKey(mockpermit.APIKey),
		permit.WithAPIURL(url),
		permit.WithPDPURL("http://localhost:7766"),
		permit.WithScope(mockpermit.ProjectID, mockpermit.EnvironmentID),
	)
	if err != nil {
		t.Fatalf("permit.New: %v", err)
	}
	return userAttributesClient{
		client: client,
		api: apiclient.New(apiclient.Config{
			HTTPClient: httpclient.New("test"), URL: url, Key: mockpermit.APIKey,
			ProjectID: mockpermit.ProjectID, EnvironmentID: mockpermit.EnvironmentID,
		}),
	}
}

// TestUserAttributeHTTPRoutes checks that each request the client builds itself is
// the request that the mock's route for it serves.
func TestUserAttributeHTTPRoutes(t *testing.T) {
	plan := userAttributeModel{Key: types.StringValue("x"), Type: types.StringValue("string")}

	mockpermit.CheckHTTPRoutes(t, mockpermit.ResourceAttributes,
		map[string]func(ctx context.Context, url string){
			"user_attributes.Create (HTTP)": func(ctx context.Context, url string) {
				c := testClient(t, url)
				_, _ = c.Create(ctx, plan)
			},
			"user_attributes.Read (HTTP)": func(ctx context.Context, url string) {
				c := testClient(t, url)
				_, _ = c.Read(ctx, "x")
			},
			"user_attributes.Update (HTTP)": func(ctx context.Context, url string) {
				c := testClient(t, url)
				_, _ = c.Update(ctx, "x", plan)
			},
		})
}
