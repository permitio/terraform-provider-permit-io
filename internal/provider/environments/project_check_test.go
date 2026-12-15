package environments

import (
	"context"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/apiclient"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/httpclient"
)

// TestStaysInProject checks the check that Update makes before it sends: a plan
// that names the environment's own project, in the form of the state or another,
// lets the update go on, and one that names a project that does not exist, a
// project the environment is not in, or a project whose read fails stops it with
// an error that says why.
func TestStaysInProject(t *testing.T) {
	tests := []struct {
		name, project string
		// failPath is a path whose GET fails with a 500, or "".
		failPath string
		// wantError is "" when the update goes on.
		wantError string
		// wantReads is the number of GET requests the check sends.
		wantReads int
	}{
		{name: "the project of the state", project: mockpermit.ProjectID},
		{name: "the project ID in upper case", project: strings.ToUpper(mockpermit.ProjectID)},
		{name: "the project by key", project: mockpermit.ProjectKey, wantReads: 1},
		{
			name: "a project that does not exist", project: "missing-project",
			wantError: `(?s)Permit.io project not found.*"missing-project".*404.*` +
				`stays in its project`,
			wantReads: 2,
		},
		{
			name: "another project", project: mockpermit.OtherProjectKey,
			wantError: `(?s)Unable to update environment.*not in the project "` +
				mockpermit.OtherProjectKey + `".*apply again`,
			wantReads: 2,
		},
		{
			name: "a failed read", project: mockpermit.ProjectKey,
			failPath:  "/v2/projects/" + mockpermit.ProjectKey + "/envs/" + mockpermit.ObjectID(1),
			wantError: `(?s)Unable to read environment.*500`,
			wantReads: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			m := mockpermit.New(t, mockpermit.Environments)
			r := EnvironmentResource{client: environmentClient{api: apiclient.New(
				apiclient.Config{
					HTTPClient: httpclient.New("test"), URL: m.URL, Key: mockpermit.APIKey,
					ProjectID: mockpermit.ProjectID,
				})}}
			created, err := r.client.create(ctx, mockpermit.ProjectID,
				environmentCreate{Key: "staging", Name: "Staging"})
			if err != nil {
				t.Fatalf("create the environment: %v", err)
			}
			state := created.toModel(types.StringValue(mockpermit.ProjectID))
			if tt.failPath != "" {
				stop := m.FailRequests(http.MethodGet, tt.failPath,
					http.StatusInternalServerError, 0)
				defer stop()
			}
			var diags diag.Diagnostics

			stays := r.staysInProject(ctx, tt.project, state, &diags)

			if want := tt.wantError == ""; stays != want {
				t.Errorf("staysInProject = %t, want %t", stays, want)
			}
			if tt.wantError == "" && diags.HasError() {
				t.Errorf("got errors %v, want none", diags.Errors())
			}
			if tt.wantError != "" {
				if len(diags.Errors()) != 1 {
					t.Fatalf("got errors %v, want one", diags.Errors())
				}
				got := diags.Errors()[0].Summary() + "\n" + diags.Errors()[0].Detail()
				if !regexp.MustCompile(tt.wantError).MatchString(got) {
					t.Errorf("got error %q, want one that matches %s", got, tt.wantError)
				}
			}
			if got := len(m.RequestsUnder(http.MethodGet, "/v2/projects/")); got != tt.wantReads {
				t.Errorf("the check sent %d reads, want %d", got, tt.wantReads)
			}
		})
	}
}
