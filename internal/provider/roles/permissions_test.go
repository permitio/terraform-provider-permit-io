package roles

import (
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
	permit "github.com/permitio/permit-golang/v2"
	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
)

// TestUpdateFailedPermissionChange checks that an update of a role's permissions stops
// at the first request that fails and returns its error, for a top-level role and a role
// of a resource: the update removes a permission before it adds one, and a success whose
// body is not a role is a failure too.
func TestUpdateFailedPermissionChange(t *testing.T) {
	const role = `{"id": "r", "key": "admin", "name": "Admin", "permissions": ["read", "write"],
		"extends": [], "organization_id": "o", "project_id": "p", "environment_id": "e",
		"created_at": "2026-01-02T03:04:05Z", "updated_at": "2026-01-02T03:04:05Z"}`
	type answer struct {
		status int
		body   string
	}
	roles := []struct {
		name     string
		resource types.String
		path     string
	}{
		{"top-level role", types.StringNull(), "/roles/admin"},
		{"resource role", types.StringValue("document"), "/resources/document/roles/admin"},
	}
	tests := []struct {
		name           string
		remove, assign answer
		wantErr        string
		wantChanges    []string
	}{
		{
			name:        "the removal is refused",
			remove:      answer{http.StatusUnprocessableEntity, `{"message": "cannot remove"}`},
			wantErr:     "cannot remove",
			wantChanges: []string{http.MethodDelete},
		},
		{
			name:        "the removal answers without a role",
			remove:      answer{http.StatusOK, `["done"]`},
			wantErr:     "200",
			wantChanges: []string{http.MethodDelete},
		},
		{
			name:        "the assignment is refused",
			remove:      answer{http.StatusOK, role},
			assign:      answer{http.StatusUnprocessableEntity, `{"message": "cannot assign"}`},
			wantErr:     "cannot assign",
			wantChanges: []string{http.MethodDelete, http.MethodPost},
		},
	}
	for _, r := range roles {
		for _, tt := range tests {
			t.Run(r.name+"/"+tt.name, func(t *testing.T) {
				path := "/v2/schema/" + mockpermit.ProjectID + "/" + mockpermit.EnvironmentID + r.path
				answers := map[string]answer{
					http.MethodPatch + " " + path:                   {http.StatusOK, role},
					http.MethodGet + " " + path:                     {http.StatusOK, role},
					http.MethodDelete + " " + path + "/permissions": tt.remove,
					http.MethodPost + " " + path + "/permissions":   tt.assign,
				}
				var changes []string
				server := httptest.NewServer(http.HandlerFunc(
					func(w http.ResponseWriter, req *http.Request) {
						if req.Method == http.MethodDelete || req.Method == http.MethodPost {
							changes = append(changes, req.Method)
						}
						got, ok := answers[req.Method+" "+req.URL.Path]
						if !ok || got.status == 0 {
							t.Errorf("unexpected request %s %s", req.Method, req.URL.Path)
							got.status = http.StatusNotImplemented
						}
						w.Header().Set("Content-Type", "application/json")
						w.WriteHeader(got.status)
						_, _ = io.WriteString(w, got.body)
					}))
				defer server.Close()

				client := testClient(server.URL)
				var err error
				client.client, err = permit.New(
					permit.WithAPIKey(mockpermit.APIKey),
					permit.WithAPIURL(server.URL),
					permit.WithScope(mockpermit.ProjectID, mockpermit.EnvironmentID),
					permit.WithRetry(permit.RetryPolicy{}),
				)
				if err != nil {
					t.Fatalf("building the SDK client: %v", err)
				}
				_, err = client.Update(t.Context(), roleModel{
					Key: types.StringValue("admin"), Name: types.StringValue("Admin"),
					Resource: r.resource, Permissions: stringSet([]string{"read", "create"}),
				}, configuredSets{permissions: true})

				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("Update = %v, want an error with %q", err, tt.wantErr)
				}
				if !slices.Equal(changes, tt.wantChanges) {
					t.Errorf("permission requests = %v, want %v", changes, tt.wantChanges)
				}
			})
		}
	}
}
