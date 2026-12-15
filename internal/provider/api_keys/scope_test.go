package api_keys

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/apiclient"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/httpclient"
)

// TestReadScopeComparesTheEnvironmentsProject checks that readScope fails for a
// key of an environment when the API answers the environment with the ID of
// another project than the one the key names, by key or ID, that it reads the
// project only when it is named by key, and that the create error says so.
func TestReadScopeComparesTheEnvironmentsProject(t *testing.T) {
	tests := []struct {
		name, project, environmentProjectID string
		// projectStatus is the status of the read of the project, which answers with
		// mockpermit.ProjectID.
		projectStatus int
		wantFailed    string
		wantError     string
		wantProjects  int
	}{
		{
			name: "project by ID", project: mockpermit.ProjectID,
			environmentProjectID: strings.ToUpper(mockpermit.ProjectID),
		},
		{
			name: "project by key", project: mockpermit.ProjectKey,
			environmentProjectID: mockpermit.ProjectID, projectStatus: http.StatusOK,
			wantProjects: 1,
		},
		{
			name: "no project ID", project: mockpermit.ProjectKey,
		},
		{
			name: "other project by ID", project: mockpermit.ProjectID,
			environmentProjectID: mockpermit.OtherProjectID, projectStatus: http.StatusOK,
			wantFailed: "environment", wantProjects: 1,
			wantError: "the Permit.io API found the environment " + mockpermit.EnvironmentID +
				` in the project "` + mockpermit.ProjectID + `", the project ` +
				mockpermit.ProjectID + ", but it is an environment of the project " +
				mockpermit.OtherProjectID,
		},
		{
			name: "other project by key", project: mockpermit.ProjectKey,
			environmentProjectID: mockpermit.OtherProjectID, projectStatus: http.StatusOK,
			wantFailed: "environment", wantProjects: 1,
			wantError: `in the project "` + mockpermit.ProjectKey + `", the project ` +
				mockpermit.ProjectID + ", but it is an environment of the project " +
				mockpermit.OtherProjectID,
		},
		{
			name: "failed project read", project: mockpermit.ProjectKey,
			environmentProjectID: mockpermit.OtherProjectID,
			projectStatus:        http.StatusInternalServerError,
			wantFailed:           "project", wantProjects: 1, wantError: "500",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			projects := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,
				request *http.Request,
			) {
				w.Header().Set("Content-Type", "application/json")
				if strings.Contains(request.URL.Path, "/envs/") {
					_, _ = fmt.Fprintf(w, `{"id": %q, "key": %q, "project_id": %q}`,
						mockpermit.EnvironmentID, mockpermit.EnvironmentKey,
						tt.environmentProjectID)
					return
				}
				projects++
				w.WriteHeader(tt.projectStatus)
				_, _ = fmt.Fprintf(w, `{"id": %q, "key": %q}`, mockpermit.ProjectID,
					mockpermit.ProjectKey)
			}))
			t.Cleanup(server.Close)
			r := &APIKeyResource{client: apiKeyClient{api: apiclient.New(apiclient.Config{
				HTTPClient: httpclient.New("test"), URL: server.URL, Key: mockpermit.APIKey,
			})}}
			model := apiKeyModel{
				ObjectType:  types.StringValue(objectTypeEnvironment),
				Project:     types.StringValue(tt.project),
				Environment: types.StringValue(mockpermit.EnvironmentKey),
			}

			scope, failed, err := r.readScope(t.Context(), model)
			if projects != tt.wantProjects {
				t.Errorf("read the project %d times, want %d", projects, tt.wantProjects)
			}
			if failed != tt.wantFailed {
				t.Errorf("readScope() failed attribute = %q, want %q", failed, tt.wantFailed)
			}
			if tt.wantError == "" {
				want := scopeIDs{projectID: tt.environmentProjectID,
					environmentID: mockpermit.EnvironmentID}
				if err != nil || scope != want {
					t.Errorf("readScope() = %+v, %v, want %+v, nil", scope, err, want)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantError) {
				t.Fatalf("readScope() error = %v, want it to contain %q", err, tt.wantError)
			}
			if failed != "environment" {
				return
			}
			var diags diag.Diagnostics
			addScopeError(&diags, failed, model, err)
			errs := diags.Errors()
			if len(errs) != 1 || errs[0].Summary() != "Wrong Permit.io environment" {
				t.Fatalf("diagnostics = %v, want one Wrong Permit.io environment error", diags)
			}
			wantDetail := `Set environment to the key or ID of an environment of the ` +
				`project "` + tt.project + `".`
			if !strings.Contains(errs[0].Detail(), wantDetail) {
				t.Errorf("error detail = %q, want it to contain %q", errs[0].Detail(),
					wantDetail)
			}
		})
	}
}
