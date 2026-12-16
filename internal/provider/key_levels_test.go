package provider

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	fwprovider "github.com/hashicorp/terraform-plugin-framework/provider"
	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-plugin-log/tflogtest"
	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	permitConfig "github.com/permitio/permit-golang/pkg/config"
	"github.com/permitio/permit-golang/pkg/models"
	"github.com/permitio/permit-golang/pkg/permit"
	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/apiclient"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/httpclient"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/providerdata"
)

// TestScopeLookupRoutes checks that the project and environment reads of Configure
// reach the routes of mockpermit.ScopeLookups.
func TestScopeLookupRoutes(t *testing.T) {
	client := func(url string) *apiclient.Client {
		return apiclient.New(apiclient.Config{
			HTTPClient: httpclient.New("test"), URL: url, Key: mockpermit.APIKey,
		})
	}
	mockpermit.CheckHTTPRoutes(t, mockpermit.ScopeLookups,
		map[string]func(ctx context.Context, url string){
			"provider.readProject (HTTP)": func(ctx context.Context, url string) {
				_, _ = readProject(ctx, client(url), mockpermit.ProjectKey)
			},
			"provider.readEnvironment (HTTP)": func(ctx context.Context, url string) {
				_, _ = readEnvironment(ctx, client(url), mockpermit.ProjectID,
					mockpermit.EnvironmentKey)
			},
		})
}

// keyLevelCase is a provider configured with an API key of level and the project
// and environment settings in block, the provider block's arguments, and env, the
// environment variables.
type keyLevelCase struct {
	name  string
	level mockpermit.KeyLevel
	block map[string]string
	env   map[string]string
}

// configure starts a mock that reports a key of the case's level, sets the case's
// environment variables, and runs Configure with the case's provider block.
func (c keyLevelCase) configure(t *testing.T) (*mockpermit.Server, *fwprovider.ConfigureResponse) {
	t.Helper()
	m := mockpermit.New(t, mockpermit.ScopeLookups, mockpermit.Tenants)
	m.SetKeyLevel(c.level)
	for name, value := range c.env {
		t.Setenv(name, value)
	}
	return m, configureBlock(t, stringBlock(c.block))
}

// stringBlock returns a provider block that sets each argument in arguments to its
// string value.
func stringBlock(arguments map[string]string) map[string]tftypes.Value {
	block := map[string]tftypes.Value{}
	for attribute, value := range arguments {
		block[attribute] = tftypes.NewValue(tftypes.String, value)
	}
	return block
}

// TestConfigureByKeyLevel configures the provider with a key of each level and the
// project and environment settings it takes, from the provider block and from the
// environment variables, by key and by ID. The provider's own requests and the
// SDK's then work in the IDs of the project and environment, the provider's own
// client has the organization ID of the key's scope, and the provider reads each
// project and environment a setting names once.
func TestConfigureByKeyLevel(t *testing.T) {
	const (
		projectPath     = "/v2/projects/"
		environmentPath = projectPath + mockpermit.ProjectID + "/envs/"
	)
	tests := []struct {
		keyLevelCase
		wantProject     string
		wantEnvironment string
		// wantReads are the paths of the project and environment reads.
		wantReads []string
	}{
		{
			keyLevelCase: keyLevelCase{name: "environment-level key alone"},
			wantProject:  mockpermit.ProjectID, wantEnvironment: mockpermit.EnvironmentID,
		},
		{
			keyLevelCase: keyLevelCase{
				name: "environment-level key with its project and environment by key",
				block: map[string]string{
					"project": mockpermit.ProjectKey, "environment": mockpermit.EnvironmentKey,
				},
			},
			wantProject: mockpermit.ProjectID, wantEnvironment: mockpermit.EnvironmentID,
			wantReads: []string{
				projectPath + mockpermit.ProjectKey + "/envs/" + mockpermit.EnvironmentID,
				environmentPath + mockpermit.EnvironmentKey,
			},
		},
		{
			keyLevelCase: keyLevelCase{
				name: "environment-level key with its project by ID and environment by key",
				env: map[string]string{
					"PERMITIO_PROJECT":     mockpermit.ProjectID,
					"PERMITIO_ENVIRONMENT": mockpermit.EnvironmentKey,
				},
			},
			wantProject: mockpermit.ProjectID, wantEnvironment: mockpermit.EnvironmentID,
			wantReads: []string{environmentPath + mockpermit.EnvironmentKey},
		},
		{
			keyLevelCase: keyLevelCase{
				name: "environment-level key with its environment by ID in the environment",
				env:  map[string]string{"PERMITIO_ENVIRONMENT": dashed(mockpermit.EnvironmentID)},
			},
			wantProject: mockpermit.ProjectID, wantEnvironment: mockpermit.EnvironmentID,
		},
		{
			keyLevelCase: keyLevelCase{
				name: "project-level key with an environment", level: mockpermit.ProjectLevel,
				block: map[string]string{"environment": mockpermit.EnvironmentKey},
			},
			wantProject: mockpermit.ProjectID, wantEnvironment: mockpermit.EnvironmentID,
			wantReads: []string{environmentPath + mockpermit.EnvironmentKey},
		},
		{
			keyLevelCase: keyLevelCase{
				name:  "project-level key with its project and an environment by ID",
				level: mockpermit.ProjectLevel,
				env: map[string]string{
					"PERMITIO_PROJECT":     strings.ToUpper(mockpermit.ProjectID),
					"PERMITIO_ENVIRONMENT": mockpermit.EnvironmentID,
				},
			},
			wantProject: mockpermit.ProjectID, wantEnvironment: mockpermit.EnvironmentID,
			wantReads: []string{environmentPath + mockpermit.EnvironmentID},
		},
		{
			keyLevelCase: keyLevelCase{
				name: "project-level key without an environment", level: mockpermit.ProjectLevel,
			},
			wantProject: mockpermit.ProjectID,
		},
		{
			keyLevelCase: keyLevelCase{
				name:  "organization-level key with a project and an environment",
				level: mockpermit.OrganizationLevel,
				block: map[string]string{"project": mockpermit.ProjectKey},
				env:   map[string]string{"PERMITIO_ENVIRONMENT": mockpermit.EnvironmentKey},
			},
			wantProject: mockpermit.ProjectID, wantEnvironment: mockpermit.EnvironmentID,
			wantReads: []string{projectPath + mockpermit.ProjectKey,
				environmentPath + mockpermit.EnvironmentKey},
		},
		{
			keyLevelCase: keyLevelCase{
				name: "organization-level key with a project", level: mockpermit.OrganizationLevel,
				env: map[string]string{"PERMITIO_PROJECT": mockpermit.ProjectKey},
			},
			wantProject: mockpermit.ProjectID,
			wantReads:   []string{projectPath + mockpermit.ProjectKey},
		},
		{
			keyLevelCase: keyLevelCase{
				name: "organization-level key alone", level: mockpermit.OrganizationLevel,
			},
		},
		{
			keyLevelCase: keyLevelCase{
				name: "block wins over the environment variables", level: mockpermit.ProjectLevel,
				block: map[string]string{
					"project": mockpermit.ProjectKey, "environment": mockpermit.EnvironmentKey,
				},
				env: map[string]string{
					"PERMITIO_PROJECT": "missing", "PERMITIO_ENVIRONMENT": "missing",
				},
			},
			wantProject: mockpermit.ProjectID, wantEnvironment: mockpermit.EnvironmentID,
			wantReads: []string{projectPath + mockpermit.ProjectKey,
				environmentPath + mockpermit.EnvironmentKey},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, resp := tt.configure(t)

			if len(resp.Diagnostics) != 0 {
				t.Fatalf("Configure() diagnostics = %v, want none", resp.Diagnostics)
			}
			data, ok := resp.ResourceData.(*providerdata.Data)
			if !ok {
				t.Fatalf("Configure() ResourceData is %T, want *providerdata.Data",
					resp.ResourceData)
			}
			want := m.URL + "/v2/schema/" + tt.wantProject + "/" + tt.wantEnvironment
			if got := data.API.SchemaURL(); got != want {
				t.Errorf("schema URL of the provider's own requests = %q, want %q", got, want)
			}
			if got := data.API.EnvironmentID(); got != tt.wantEnvironment {
				t.Errorf("EnvironmentID() = %q, want %q", got, tt.wantEnvironment)
			}
			if got := data.API.OrganizationID(); got != mockpermit.OrganizationID {
				t.Errorf("OrganizationID() = %q, want %q", got, mockpermit.OrganizationID)
			}
			checkReads(t, m, tt.wantReads)
			if tt.wantEnvironment == "" {
				return
			}
			if _, err := data.Client.Api.Tenants.Create(t.Context(),
				*models.NewTenantCreate("acme", "Acme")); err != nil {
				t.Fatalf("creating a tenant through the SDK client: %v", err)
			}
			tenants := "/v2/facts/" + tt.wantProject + "/" + tt.wantEnvironment + "/tenants"
			if got := m.Requests(http.MethodPost, tenants); len(got) != 1 {
				t.Errorf("SDK tenant creates at %s = %d, want 1", tenants, len(got))
			}
		})
	}
}

// dashed returns id, 32 hex digits, with the dashes of a UUID.
func dashed(id string) string {
	return id[:8] + "-" + id[8:12] + "-" + id[12:16] + "-" + id[16:20] + "-" + id[20:]
}

// checkReads fails the test unless the paths of the project and environment reads
// that the mock got are want, in order.
func checkReads(t *testing.T, m *mockpermit.Server, want []string) {
	t.Helper()
	var got []string
	for _, r := range m.RequestsUnder(http.MethodGet, "/v2/projects/") {
		got = append(got, r.Path)
	}
	if !slices.Equal(got, want) {
		t.Errorf("project and environment reads = %q, want %q", got, want)
	}
}

// TestConfigureFailsOnTheWrongProjectOrEnvironment checks that Configure fails,
// without handing resources a client, when a project or environment setting names
// one that does not exist, one that is not the API key's, or an environment
// without its project with an organization-level key. The error is on the
// argument when the provider block sets it, and names the environment variable
// otherwise.
func TestConfigureFailsOnTheWrongProjectOrEnvironment(t *testing.T) {
	tests := []struct {
		keyLevelCase
		// wantPath is the argument the error is on, or "" for an error without a
		// path.
		wantPath    string
		wantSummary string
		want        []string
		// wantReads are the paths of the project and environment reads.
		wantReads []string
	}{
		{
			keyLevelCase: keyLevelCase{
				name:  "another project with an environment-level key",
				block: map[string]string{"project": mockpermit.OtherProjectKey},
			},
			wantPath: "project", wantSummary: "Wrong Permit.io project",
			want: []string{`project is "` + mockpermit.OtherProjectKey + `", but the API key ` +
				`is an environment-level key of the environment ` + mockpermit.EnvironmentID +
				` in the project ` + mockpermit.ProjectID + `, and the Permit.io API has no ` +
				`such environment in a project with this key or ID. Leave project out`},
			wantReads: []string{"/v2/projects/" + mockpermit.OtherProjectKey + "/envs/" +
				mockpermit.EnvironmentID},
		},
		{
			keyLevelCase: keyLevelCase{
				name: "another environment with an environment-level key",
				env:  map[string]string{"PERMITIO_ENVIRONMENT": mockpermit.OtherEnvironmentKey},
			},
			wantSummary: "Wrong Permit.io environment",
			want: []string{`PERMITIO_ENVIRONMENT is "` + mockpermit.OtherEnvironmentKey +
				`", the environment ` + mockpermit.OtherEnvironmentID + `, but the API key ` +
				`is an environment-level key of the environment ` + mockpermit.EnvironmentID +
				`. Leave PERMITIO_ENVIRONMENT out`},
			wantReads: []string{"/v2/projects/" + mockpermit.ProjectID + "/envs/" +
				mockpermit.OtherEnvironmentKey},
		},
		{
			keyLevelCase: keyLevelCase{
				name: "another project with a project-level key", level: mockpermit.ProjectLevel,
				env: map[string]string{"PERMITIO_PROJECT": mockpermit.OtherProjectID},
			},
			wantSummary: "Wrong Permit.io project",
			want: []string{"but the API key is a project-level key of the project " +
				mockpermit.ProjectID},
			wantReads: []string{"/v2/projects/" + mockpermit.OtherProjectID},
		},
		{
			keyLevelCase: keyLevelCase{
				name: "unknown environment with a project-level key", level: mockpermit.ProjectLevel,
				block: map[string]string{"environment": "staging"},
			},
			wantPath: "environment", wantSummary: "Permit.io environment not found",
			want: []string{`environment is "staging", but the Permit.io API has no ` +
				`environment of the project ` + mockpermit.ProjectID + ` with this key or ID ` +
				`that the API key can read. Set environment to the key or ID of the ` +
				`environment to manage.`},
			wantReads: []string{"/v2/projects/" + mockpermit.ProjectID + "/envs/staging"},
		},
		{
			keyLevelCase: keyLevelCase{
				name:  "unknown project with an organization-level key",
				level: mockpermit.OrganizationLevel,
				env: map[string]string{
					"PERMITIO_PROJECT": "billing", "PERMITIO_ENVIRONMENT": mockpermit.EnvironmentKey,
				},
			},
			wantSummary: "Permit.io project not found",
			want: []string{`PERMITIO_PROJECT is "billing", but the Permit.io API has no ` +
				`project with this key or ID`},
			wantReads: []string{"/v2/projects/billing"},
		},
		{
			keyLevelCase: keyLevelCase{
				name:  "environment without a project with an organization-level key",
				level: mockpermit.OrganizationLevel,
				block: map[string]string{"environment": mockpermit.EnvironmentKey},
			},
			wantPath: "environment", wantSummary: "Missing Permit.io project",
			want: []string{`environment is "` + mockpermit.EnvironmentKey + `", but project ` +
				`is not set. The API key is an organization-level key`, "PERMITIO_PROJECT"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, resp := tt.configure(t)

			checkSettingError(t, resp, tt.wantPath, tt.wantSummary, tt.want...)
			checkReads(t, m, tt.wantReads)
		})
	}
}

// checkSettingError fails the test unless resp, the response of Configure, holds
// exactly one error, with this summary, on the argument wantPath or on no path when
// wantPath is "", whose detail contains each of want, and no provider data.
func checkSettingError(t *testing.T, resp *fwprovider.ConfigureResponse, wantPath,
	wantSummary string, want ...string,
) {
	t.Helper()
	if resp.ResourceData != nil || resp.DataSourceData != nil {
		t.Error("Configure() failed but set the client, want none")
	}
	errs := resp.Diagnostics.Errors()
	if len(errs) != 1 {
		t.Fatalf("Configure() errors = %v, want exactly one", errs)
	}
	if got := errs[0].Summary(); got != wantSummary {
		t.Errorf("error summary = %q, want %q", got, wantSummary)
	}
	gotPath := ""
	if withPath, ok := errs[0].(diag.DiagnosticWithPath); ok {
		gotPath = withPath.Path().String()
	}
	if gotPath != wantPath {
		t.Errorf("error path = %q, want %q", gotPath, wantPath)
	}
	for _, w := range want {
		if !strings.Contains(errs[0].Detail(), w) {
			t.Errorf("error detail = %q, want it to contain %q", errs[0].Detail(), w)
		}
	}
}

// TestConfigureFailsWhenALookupFails checks the error of a project or environment
// read that the API answers with an error other than 404: the status, the API's
// message and a hint.
func TestConfigureFailsWhenALookupFails(t *testing.T) {
	tests := []struct {
		name     string
		level    mockpermit.KeyLevel
		path     string
		status   int
		block    map[string]string
		wantPath string
		want     []string
		notWant  []string
	}{
		{
			name: "project read forbidden", level: mockpermit.ProjectLevel,
			path:   "/v2/projects/" + mockpermit.ProjectKey,
			status: http.StatusForbidden,
			block:  map[string]string{"project": mockpermit.ProjectKey},
			want: []string{"Unable to read the Permit.io project " +
				`"` + mockpermit.ProjectKey + `": 403 Forbidden`,
				"did not let the API key read the project. Check project",
				"The provider takes the ID of the API key's own project, " +
					mockpermit.ProjectID + ", without reading it: set project to that ID, " +
					"or leave project out."},
			wantPath: "project",
		},
		{
			name:   "key's environment read under the project forbidden",
			path:   "/v2/projects/" + mockpermit.ProjectKey + "/envs/" + mockpermit.EnvironmentID,
			status: http.StatusForbidden,
			block:  map[string]string{"project": mockpermit.ProjectKey},
			want: []string{"Unable to read the Permit.io project " +
				`"` + mockpermit.ProjectKey + `": 403 Forbidden`,
				"did not let the API key read the project. Check project",
				"The provider takes the ID of the API key's own project, " +
					mockpermit.ProjectID + ", without reading it: set project to that ID, " +
					"or leave project out."},
			wantPath: "project",
		},
		{
			name:   "key's own environment read forbidden",
			path:   "/v2/projects/" + mockpermit.ProjectID + "/envs/" + mockpermit.EnvironmentKey,
			status: http.StatusForbidden,
			block:  map[string]string{"environment": mockpermit.EnvironmentKey},
			want: []string{"did not let the API key read the environment. Check environment",
				"The provider takes the ID of the API key's own environment, " +
					mockpermit.EnvironmentID + ", without reading it: set environment to " +
					"that ID, or leave environment out."},
			wantPath: "environment",
		},
		{
			name:  "environment read forbidden with a project-level key",
			level: mockpermit.ProjectLevel,
			path: "/v2/projects/" + mockpermit.ProjectID + "/envs/" +
				mockpermit.EnvironmentKey,
			status:   http.StatusForbidden,
			block:    map[string]string{"environment": mockpermit.EnvironmentKey},
			want:     []string{"did not let the API key read the environment"},
			notWant:  []string{"without reading it"},
			wantPath: "environment",
		},
		{
			name:     "project read forbidden with an organization-level key",
			level:    mockpermit.OrganizationLevel,
			path:     "/v2/projects/" + mockpermit.ProjectKey,
			status:   http.StatusUnauthorized,
			block:    map[string]string{"project": mockpermit.ProjectKey},
			want:     []string{"401 Unauthorized", "did not let the API key read the project"},
			notWant:  []string{"without reading it"},
			wantPath: "project",
		},
		{
			name: "environment read failing", level: mockpermit.ProjectLevel,
			path: "/v2/projects/" + mockpermit.ProjectID + "/envs/" +
				mockpermit.EnvironmentKey,
			status: http.StatusInternalServerError,
			block:  map[string]string{"environment": mockpermit.EnvironmentKey},
			want: []string{"Unable to read the Permit.io environment of the project " +
				mockpermit.ProjectID + ` "` + mockpermit.EnvironmentKey +
				`": 500 Internal Server Error`, "failed to handle the request"},
			notWant:  []string{"did not let the API key"},
			wantPath: "environment",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := mockpermit.New(t, mockpermit.ScopeLookups)
			m.SetKeyLevel(tt.level)
			stop := m.FailRequests(http.MethodGet, tt.path, tt.status, 0)

			resp := configureBlock(t, stringBlock(tt.block))
			stop()

			checkSettingError(t, resp, tt.wantPath, "Unable to read the Permit.io "+tt.wantPath,
				tt.want...)
			for _, notWant := range tt.notWant {
				if detail := resp.Diagnostics.Errors()[0].Detail(); strings.Contains(detail,
					notWant) {
					t.Errorf("error detail = %q, want no %q", detail, notWant)
				}
			}
		})
	}
}

// TestConfigureRedactsAKeyInAProjectOrEnvironment puts an API key in a project or
// environment setting by mistake and checks that neither the error, which quotes
// the setting, nor the log shows it.
func TestConfigureRedactsAKeyInAProjectOrEnvironment(t *testing.T) {
	const misplaced = "permit_key_FAKEmisplaced0123"
	tests := []struct {
		keyLevelCase
		wantSummary string
	}{
		{
			keyLevelCase: keyLevelCase{
				name: "project with an environment-level key",
				env:  map[string]string{"PERMITIO_PROJECT": misplaced},
			},
			wantSummary: "Wrong Permit.io project",
		},
		{
			keyLevelCase: keyLevelCase{
				name:  "environment with an environment-level key",
				block: map[string]string{"environment": misplaced},
			},
			wantSummary: "Permit.io environment not found",
		},
		{
			keyLevelCase: keyLevelCase{
				name: "project with a project-level key", level: mockpermit.ProjectLevel,
				block: map[string]string{"project": misplaced},
			},
			wantSummary: "Permit.io project not found",
		},
		{
			keyLevelCase: keyLevelCase{
				name:  "project with an organization-level key",
				level: mockpermit.OrganizationLevel,
				env:   map[string]string{"PERMITIO_PROJECT": misplaced},
			},
			wantSummary: "Permit.io project not found",
		},
		{
			keyLevelCase: keyLevelCase{
				name:  "environment without a project with an organization-level key",
				level: mockpermit.OrganizationLevel,
				env:   map[string]string{"PERMITIO_ENVIRONMENT": misplaced},
			},
			wantSummary: "Missing Permit.io project",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := mockpermit.New(t, mockpermit.ScopeLookups)
			m.SetKeyLevel(tt.level)
			for name, value := range tt.env {
				t.Setenv(name, value)
			}
			var logs bytes.Buffer

			resp := configureInContext(tflogtest.RootLogger(t.Context(), &logs), t,
				stringBlock(tt.block))

			errs := resp.Diagnostics.Errors()
			if len(errs) != 1 || errs[0].Summary() != tt.wantSummary {
				t.Fatalf("Configure() errors = %v, want one %q", errs, tt.wantSummary)
			}
			if detail := errs[0].Detail(); strings.Contains(detail, misplaced) ||
				!strings.Contains(detail, "[REDACTED]") {
				t.Errorf("error detail = %q, want the setting redacted", detail)
			}
			entry := logEntry(t, &logs, "Instantiating Permit.io client")
			if strings.Contains(entry, misplaced) {
				t.Errorf("log entry = %s, want it without %q", entry, misplaced)
			}
		})
	}
}

// TestResolveTargetComparesTheEnvironmentsProject checks that an environment
// setting fails when the API answers the environment's read in the provider's
// project with an environment of another project.
func TestResolveTargetComparesTheEnvironmentsProject(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,
		_ *http.Request,
	) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"id": %q, "project_id": %q}`, mockpermit.OtherEnvironmentID,
			mockpermit.OtherProjectID)
	}))
	t.Cleanup(server.Close)
	api := apiclient.New(apiclient.Config{
		HTTPClient: server.Client(), URL: server.URL, Key: mockpermit.APIKey,
	})
	scope := permitConfig.NewPermitContext(permitConfig.ProjectAPIKeyLevel,
		mockpermit.ProjectID, "")
	settings := providerSettings{
		apiKey: mockpermit.APIKey,
		environment: setting{
			value: mockpermit.OtherEnvironmentID, source: "environment",
			attribute: "environment",
		},
	}

	target, diags := resolveTarget(t.Context(), api, scope, settings)

	if target != nil {
		t.Errorf("resolveTarget() = %+v, want none", target)
	}
	errs := diags.Errors()
	if len(errs) != 1 || errs[0].Summary() != "Wrong Permit.io environment" {
		t.Fatalf("diagnostics = %v, want one Wrong Permit.io environment error", diags)
	}
	want := `environment is "` + mockpermit.OtherEnvironmentID + `", which the Permit.io ` +
		`API found in the project ` + mockpermit.ProjectID + `, but it is an environment ` +
		`of the project ` + mockpermit.OtherProjectID + `. Set environment to the key or ` +
		`ID of an environment of the project ` + mockpermit.ProjectID + `.`
	if errs[0].Detail() != want {
		t.Errorf("error detail = %q, want %q", errs[0].Detail(), want)
	}
}

// TestCheckKeyProjectComparesTheProjectID checks that, with an environment-level
// key, a project setting fails when the API finds the key's environment under it
// but answers with another project.
func TestCheckKeyProjectComparesTheProjectID(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,
		_ *http.Request,
	) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"id": %q, "project_id": %q}`, mockpermit.EnvironmentID,
			mockpermit.OtherProjectID)
	}))
	t.Cleanup(server.Close)
	api := apiclient.New(apiclient.Config{
		HTTPClient: server.Client(), URL: server.URL, Key: mockpermit.APIKey,
	})
	scope := permitConfig.NewPermitContext(permitConfig.EnvironmentAPIKeyLevel,
		mockpermit.ProjectID, mockpermit.EnvironmentID)
	settings := providerSettings{
		apiKey: mockpermit.APIKey,
		project: setting{
			value: mockpermit.OtherProjectKey, source: "PERMITIO_PROJECT", attribute: "project",
		},
	}

	var diags diag.Diagnostics
	if checkKeyProject(t.Context(), api, &diags, scope, settings) {
		t.Fatal("checkKeyProject() = true, want false")
	}
	errs := diags.Errors()
	if len(errs) != 1 || errs[0].Summary() != "Wrong Permit.io project" {
		t.Fatalf("diagnostics = %v, want one Wrong Permit.io project error", diags)
	}
	want := `PERMITIO_PROJECT is "` + mockpermit.OtherProjectKey + `", the project ` +
		mockpermit.OtherProjectID + `, but the API key is an environment-level key of the ` +
		`project ` + mockpermit.ProjectID + `. Leave PERMITIO_PROJECT out`
	if !strings.Contains(errs[0].Detail(), want) {
		t.Errorf("error detail = %q, want it to contain %q", errs[0].Detail(), want)
	}
}

// TestKeyLevelsWithTerraform applies and destroys a tenant with a project-level key
// and an organization-level key, the project and environment set in the provider
// block or the environment variables, and checks that the requests name the
// project and environment by ID.
func TestKeyLevelsWithTerraform(t *testing.T) {
	tests := []struct {
		name     string
		level    mockpermit.KeyLevel
		provider string
		env      map[string]string
	}{
		{
			name: "project-level key", level: mockpermit.ProjectLevel,
			provider: fmt.Sprintf("provider \"permitio\" {\n  environment = %q\n}\n",
				mockpermit.EnvironmentKey),
		},
		{
			name: "organization-level key", level: mockpermit.OrganizationLevel,
			provider: providerConfig,
			env: map[string]string{
				"PERMITIO_PROJECT":     mockpermit.ProjectKey,
				"PERMITIO_ENVIRONMENT": mockpermit.EnvironmentKey,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := mockpermit.New(t, mockpermit.ScopeLookups, mockpermit.Tenants)
			m.SetKeyLevel(tt.level)
			for name, value := range tt.env {
				t.Setenv(name, value)
			}

			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				CheckDestroy:             m.CheckEmpty,
				Steps: []resource.TestStep{{
					Config: tt.provider + `
resource "permitio_tenant" "test" {
  key  = "acme"
  name = "Acme"
}
`,
					Check: resource.TestCheckResourceAttr("permitio_tenant.test", "key", "acme"),
				}},
			})

			tenants := "/v2/facts/" + mockpermit.ProjectID + "/" + mockpermit.EnvironmentID +
				"/tenants"
			if got := m.Requests(http.MethodPost, tenants); len(got) != 1 {
				t.Errorf("tenant creates at %s = %d, want 1", tenants, len(got))
			}
			if got := m.Requests(http.MethodDelete, tenants+"/acme"); len(got) != 1 {
				t.Errorf("tenant deletes at %s/acme = %d, want 1", tenants, len(got))
			}
		})
	}
}

// TestKeyWithoutEnvironmentFailsResources checks that, with a project-level key and
// no environment, a resource and a data source fail with an error that says how to
// set the environment, before they send a request.
func TestKeyWithoutEnvironmentFailsResources(t *testing.T) {
	tests := []struct {
		name   string
		config string
		want   *regexp.Regexp
	}{
		{
			name: "resource",
			config: `
resource "permitio_tenant" "test" {
  key  = "acme"
  name = "Acme"
}
`,
			want: regexp.MustCompile(`(?s)Missing Permit\.io environment.*This\s+resource\s+` +
				`works\s+in\s+a\s+Permit\.io\s+environment.*PERMITIO_ENVIRONMENT`),
		},
		{
			name: "data source",
			config: `
data "permitio_role" "admin" {
  key = "admin"
}
`,
			want: regexp.MustCompile(`(?s)Missing Permit\.io environment.*This\s+data\s+` +
				`source\s+works\s+in\s+a\s+Permit\.io\s+environment`),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := mockpermit.New(t)
			m.SetKeyLevel(mockpermit.ProjectLevel)

			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Steps: []resource.TestStep{{
					Config:      providerConfig + tt.config,
					ExpectError: tt.want,
				}},
			})

			if got := m.Requests(http.MethodGet, apiKeyScopePath); len(got) == 0 {
				t.Error("API key scope requests = 0, want the provider configured")
			}
		})
	}
}

// TestConfigureWithoutEnvironment configures every resource type and data source
// with provider data that has a project and no environment, as a project-level key
// without an environment gives, and checks that those that manage objects outside
// an environment take it, and that every other one fails with the error that the
// provider has no environment.
func TestConfigureWithoutEnvironment(t *testing.T) {
	withoutEnvironment := []string{
		"permitio_api_key", "permitio_email_configuration", "permitio_environment",
		"permitio_policy_repo", "permitio_project", "data.permitio_environment_api_key",
	}
	data := &providerdata.Data{
		Client: permit.NewPermit(permitConfig.NewConfigBuilder(mockpermit.APIKey).Build()),
		API:    apiclient.New(apiclient.Config{ProjectID: mockpermit.ProjectID}),
	}
	ctx := t.Context()
	p := New("test")()
	configured := map[string]diag.Diagnostics{}
	for _, newResource := range p.Resources(ctx) {
		r := newResource()
		var metadata fwresource.MetadataResponse
		r.Metadata(ctx, fwresource.MetadataRequest{ProviderTypeName: "permitio"}, &metadata)
		withConfigure, ok := r.(fwresource.ResourceWithConfigure)
		if !ok {
			t.Errorf("%s has no Configure", metadata.TypeName)
			continue
		}
		var resp fwresource.ConfigureResponse
		withConfigure.Configure(ctx, fwresource.ConfigureRequest{ProviderData: data}, &resp)
		configured[metadata.TypeName] = resp.Diagnostics
	}
	for _, newDataSource := range p.DataSources(ctx) {
		d := newDataSource()
		var metadata datasource.MetadataResponse
		d.Metadata(ctx, datasource.MetadataRequest{ProviderTypeName: "permitio"}, &metadata)
		withConfigure, ok := d.(datasource.DataSourceWithConfigure)
		if !ok {
			t.Errorf("data.%s has no Configure", metadata.TypeName)
			continue
		}
		var resp datasource.ConfigureResponse
		withConfigure.Configure(ctx, datasource.ConfigureRequest{ProviderData: data}, &resp)
		configured["data."+metadata.TypeName] = resp.Diagnostics
	}

	for _, name := range withoutEnvironment {
		if _, ok := configured[name]; !ok {
			t.Errorf("the provider has no %s", name)
		}
	}
	for name, diags := range configured {
		if slices.Contains(withoutEnvironment, name) {
			if len(diags) != 0 {
				t.Errorf("%s Configure() diagnostics = %v, want none", name, diags)
			}
			continue
		}
		errs := diags.Errors()
		if len(diags) != 1 || len(errs) != 1 ||
			errs[0].Summary() != "Missing Permit.io environment" {
			t.Errorf("%s Configure() diagnostics = %v, want one Missing Permit.io "+
				"environment error", name, diags)
		}
	}
}

// TestAccProviderEnvironmentKeyWithTarget configures the provider with the
// environment-level API key in PERMITIO_API_KEY and, in PERMITIO_PROJECT and
// PERMITIO_ENVIRONMENT, the key's own project and environment by key, creates a
// tenant, imports it, and checks that destroy removed it.
func TestAccProviderEnvironmentKeyWithTarget(t *testing.T) {
	tenant := acctest.RandomWithPrefix(testAccKeyPrefix)

	resource.Test(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			project, environment := testAccEnvironmentKeyTarget(t)
			t.Setenv("PERMITIO_PROJECT", project)
			t.Setenv("PERMITIO_ENVIRONMENT", environment)
		},
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKeyLevelDestroy(t),
		Steps:                    testAccKeyLevelTenantSteps(tenant, "Environment key tenant"),
	})
}

// testAccEnvironmentKeyTarget returns the keys of the project and environment of
// PERMITIO_API_KEY, an environment-level key. It reads the environment, which the
// key may read. When the API does not let the key read its project, it returns the
// project's ID instead of its key, since the provider never reads the project of
// an environment-level key.
func testAccEnvironmentKeyTarget(t *testing.T) (project, environment string) {
	t.Helper()
	scope, api := testAccKeyScope(t)
	if scope.APIKeyLevel != permitConfig.EnvironmentAPIKeyLevel {
		t.Fatalf("PERMITIO_API_KEY is %s key, want an environment-level key",
			keyLevelName(scope.APIKeyLevel))
	}
	var read struct {
		Key string `json:"key"`
	}
	err := api.Do(t.Context(), http.MethodGet,
		api.ProjectsURL(scope.GetProject(), "envs", scope.GetEnvironment()), nil, &read)
	if err != nil {
		t.Fatalf("reading the environment %s of PERMITIO_API_KEY: %v",
			scope.GetEnvironment(), err)
	}
	environment = read.Key
	read.Key = ""
	err = api.Do(t.Context(), http.MethodGet, api.ProjectsURL(scope.GetProject()), nil, &read)
	if err != nil {
		t.Logf("PERMITIO_PROJECT is the project's ID: reading the project %s of "+
			"PERMITIO_API_KEY failed: %v", scope.GetProject(), err)
		return scope.GetProject(), environment
	}
	return read.Key, environment
}

// TestAccProjectKeyProvider configures the provider with the project-level API key
// in PERMITIO_PROJECT_API_KEY and, in PERMITIO_ENVIRONMENT, an environment of its
// project, creates a tenant there, imports it, and checks that destroy removed it.
func TestAccProjectKeyProvider(t *testing.T) {
	tenant := acctest.RandomWithPrefix(testAccKeyPrefix)

	resource.Test(t, resource.TestCase{
		PreCheck: func() {
			key := os.Getenv("PERMITIO_PROJECT_API_KEY")
			if key == "" {
				t.Fatal("PERMITIO_PROJECT_API_KEY must be set to a project-level API key " +
					"to run this acceptance test")
			}
			t.Setenv("PERMITIO_API_KEY", key)
			t.Setenv("PERMITIO_PROJECT", "")
			t.Setenv("PERMITIO_ENVIRONMENT", testAccProjectEnvironment(t))
		},
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKeyLevelDestroy(t),
		Steps:                    testAccKeyLevelTenantSteps(tenant, "Project key tenant"),
	})
}

// testAccKeyLevelTenantSteps creates the tenant key with name and imports it.
func testAccKeyLevelTenantSteps(key, name string) []resource.TestStep {
	return []resource.TestStep{
		{
			Config: providerConfig + fmt.Sprintf(`
resource "permitio_tenant" "test" {
  key  = %q
  name = %q
}
`, key, name),
			Check: resource.TestCheckResourceAttr("permitio_tenant.test", "key", key),
		},
		{
			ResourceName:      "permitio_tenant.test",
			ImportState:       true,
			ImportStateVerify: true,
		},
	}
}

// testAccCheckKeyLevelDestroy checks, through the provider configured as the test
// configured it, that destroy removed every object in the state.
func testAccCheckKeyLevelDestroy(t *testing.T) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		client := configuredClient(t)
		for address, rs := range s.RootModule().Resources {
			exists, err := testAccObjectExists(t.Context(), client, rs)
			if err != nil {
				return fmt.Errorf("checking that %s was destroyed: %w", address, err)
			}
			if exists {
				return fmt.Errorf("%s still exists in Permit after destroy", address)
			}
		}
		return nil
	}
}

// testAccKeyScope returns the scope of PERMITIO_API_KEY and a client of the API
// with that key.
func testAccKeyScope(t *testing.T) (*permitConfig.PermitContext, *apiclient.Client) {
	t.Helper()
	settings, diags := resolveSettings(PermitProviderModel{})
	if diags.HasError() {
		t.Fatalf("reading the provider settings: %v", diags)
	}
	cfg := newClientConfig(settings.apiKey, settings.apiURL, settings.timeout, "test")
	scope, _, err := resolveAPIKeyScope(t.Context(), cfg)
	if err != nil {
		t.Fatalf("reading the API key scope: %v", err)
	}
	return scope, apiclient.New(apiclient.Config{
		HTTPClient: cfg.GetHTTPClient(), URL: cfg.GetApiUrl(), Key: cfg.GetToken(),
	})
}

// testAccProjectEnvironment returns the key of an environment of the project that
// PERMITIO_API_KEY, a project-level key, belongs to: the run's scratch
// environment, whose ID CI sets in TF_ACC_ENVIRONMENT_ID, or else the first one
// whose key does not start with tf-acc-. Those are the scratch environments of
// other runs, which can be deleted while the test runs.
func testAccProjectEnvironment(t *testing.T) string {
	t.Helper()
	scope, api := testAccKeyScope(t)
	if scope.APIKeyLevel != permitConfig.ProjectAPIKeyLevel {
		t.Fatalf("PERMITIO_PROJECT_API_KEY is %s key, want a project-level key",
			keyLevelName(scope.APIKeyLevel))
	}
	type environment struct {
		Key string `json:"key"`
	}
	if scratch := os.Getenv("TF_ACC_ENVIRONMENT_ID"); scratch != "" {
		var read environment
		err := api.Do(t.Context(), http.MethodGet,
			api.ProjectsURL(scope.GetProject(), "envs", scratch), nil, &read)
		if err != nil {
			t.Fatalf("reading the environment %s of TF_ACC_ENVIRONMENT_ID: %v", scratch, err)
		}
		return read.Key
	}
	var environments []environment
	err := api.Do(t.Context(), http.MethodGet, api.ProjectsURL(scope.GetProject(), "envs"), nil,
		&environments)
	if err != nil {
		t.Fatalf("listing the environments of the project %s: %v", scope.GetProject(), err)
	}
	for _, listed := range environments {
		if !strings.HasPrefix(listed.Key, "tf-acc-") {
			return listed.Key
		}
	}
	t.Fatalf("the project %s of PERMITIO_PROJECT_API_KEY has no environment besides the "+
		"tf-acc- scratch environments", scope.GetProject())
	return ""
}
