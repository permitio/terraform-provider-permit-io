package api_keys_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
	"github.com/permitio/terraform-provider-permit-io/internal/provider"
)

var providerFactories = map[string]func() (tfprotov6.ProviderServer, error){
	"permitio": providerserver.NewProtocol6WithError(provider.New("test")()),
}

const (
	apiKeysPath = "/v2/api-key" //nolint:gosec // G101: a URL path, not a key.
	// The addresses of a key of the organization, a project and an environment.
	organizationAddress = "permitio_api_key.ci"
	projectAddress      = "permitio_api_key.deploy"
	environmentAddress  = "permitio_api_key.pdp"
)

// apiKeysConfig is a key of each object type: of the organization, of the mock's
// project and of its environment, each named by key. Each depends on the one
// before, so the mock gives their IDs in this order.
const apiKeysConfig = `
resource "permitio_api_key" "ci" {
  name         = "ci"
  object_type  = "org"
  access_level = "read"
}

resource "permitio_api_key" "deploy" {
  object_type  = "project"
  project      = "` + mockpermit.ProjectKey + `"
  access_level = "write"
  depends_on   = [permitio_api_key.ci]
}

resource "permitio_api_key" "pdp" {
  name         = "pdp"
  object_type  = "env"
  project      = "` + mockpermit.ProjectKey + `"
  environment  = "` + mockpermit.EnvironmentKey + `"
  access_level = "admin"
  depends_on   = [permitio_api_key.deploy]
}
`

// secret returns the secret the mock gives the API key with ID id.
func secret(id string) string {
	return "permit_key_mock" + id
}

// TestAPIKeyCreateImportDestroy creates a key of each object type, with an
// organization-level provider key, and checks the bodies of the creates: the
// organization of the provider's key, and the IDs of the project and environment
// that the configuration names by key, which the provider reads first; the key of
// the environment reads the project too, to check the environment's project. It imports
// each key by its ID, which sets the keys of its project and environment, and
// destroys them.
func TestAPIKeyCreateImportDestroy(t *testing.T) {
	m := mockpermit.New(t, mockpermit.APIKeys)
	m.SetKeyLevel(mockpermit.OrganizationLevel)
	organizationID, projectID, environmentID := mockpermit.ObjectID(1),
		mockpermit.ObjectID(2), mockpermit.ObjectID(3)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: apiKeysConfig,
				Check: resource.ComposeAggregateTestCheckFunc(
					checkAPIKey(organizationAddress, organizationID, map[string]string{
						"name": "ci", "object_type": "org", "access_level": "read",
					}),
					checkAPIKey(projectAddress, projectID, map[string]string{
						"object_type": "project", "project": mockpermit.ProjectKey,
						"access_level": "write",
					}),
					checkAPIKey(environmentAddress, environmentID, map[string]string{
						"name": "pdp", "object_type": "env", "project": mockpermit.ProjectKey,
						"environment": mockpermit.EnvironmentKey, "access_level": "admin",
					}),
					resource.TestCheckNoResourceAttr(organizationAddress, "project"),
					resource.TestCheckNoResourceAttr(organizationAddress, "environment"),
					resource.TestCheckNoResourceAttr(projectAddress, "name"),
					resource.TestCheckNoResourceAttr(projectAddress, "environment"),
					m.CheckRequests(http.MethodPost, apiKeysPath,
						`{"organization_id": "`+mockpermit.OrganizationID+`", "name": "ci",
						"object_type": "org", "access_level": "read"}`,
						`{"organization_id": "`+mockpermit.OrganizationID+`",
						"object_type": "project", "access_level": "write",
						"project_id": "`+mockpermit.ProjectID+`"}`,
						`{"organization_id": "`+mockpermit.OrganizationID+`", "name": "pdp",
						"object_type": "env", "access_level": "admin",
						"project_id": "`+mockpermit.ProjectID+`",
						"environment_id": "`+mockpermit.EnvironmentID+`"}`),
					// The key of the environment reads the project too, to check
					// that the environment is in it.
					checkReads(m, "/v2/projects/"+mockpermit.ProjectKey, 2),
					checkReads(m, "/v2/projects/"+mockpermit.ProjectKey+
						"/envs/"+mockpermit.EnvironmentKey, 1),
				),
			},
			{
				ResourceName:      organizationAddress,
				ImportState:       true,
				ImportStateId:     organizationID,
				ImportStateVerify: true,
			},
			{
				ResourceName:      projectAddress,
				ImportState:       true,
				ImportStateId:     projectID,
				ImportStateVerify: true,
			},
			{
				ResourceName:      environmentAddress,
				ImportState:       true,
				ImportStateId:     environmentID,
				ImportStateVerify: true,
			},
		},
	})

	for _, id := range []string{organizationID, projectID, environmentID} {
		if got := len(m.Requests(http.MethodDelete, apiKeysPath+"/"+id)); got != 1 {
			t.Errorf("destroy sent %d deletes of the API key %s, want 1", got, id)
		}
	}
}

// checkAPIKey checks the API key at address: its ID, the secret and creation time
// the mock gives it, and attributes.
func checkAPIKey(address, id string, attributes map[string]string) resource.TestCheckFunc {
	checks := []resource.TestCheckFunc{
		resource.TestCheckResourceAttr(address, "id", id),
		resource.TestCheckResourceAttr(address, "secret", secret(id)),
		resource.TestCheckResourceAttr(address, "created_at", "2026-01-01T00:00:00Z"),
	}
	for name, value := range attributes {
		checks = append(checks, resource.TestCheckResourceAttr(address, name, value))
	}
	return resource.ComposeAggregateTestCheckFunc(checks...)
}

// checkReads checks that the mock received want GET requests to path.
func checkReads(m *mockpermit.Server, path string, want int) resource.TestCheckFunc {
	return func(*terraform.State) error {
		if got := len(m.Requests(http.MethodGet, path)); got != want {
			return fmt.Errorf("GET %s: got %d requests, want %d", path, got, want)
		}
		return nil
	}
}

// TestAPIKeyScopeByID creates a key of an environment that the same apply creates
// in the other project, naming both by ID, which are unknown at plan, so the
// validation of the configuration passes them. It checks that the create sends
// their IDs, read through the IDs with no read of the project, whose ID the
// environment holds, and that the state keeps them as configured.
func TestAPIKeyScopeByID(t *testing.T) {
	m := mockpermit.New(t, mockpermit.APIKeys, mockpermit.Environments)
	environmentID := mockpermit.ObjectID(1)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: `
resource "permitio_environment" "dev" {
  project = "` + mockpermit.OtherProjectKey + `"
  key     = "dev"
  name    = "Development"
}

resource "permitio_api_key" "pdp" {
  object_type  = "env"
  project      = permitio_environment.dev.project_id
  environment  = permitio_environment.dev.id
  access_level = "read"
}
`,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectUnknownValue(environmentAddress,
							tfjsonpath.New("project")),
						plancheck.ExpectUnknownValue(environmentAddress,
							tfjsonpath.New("environment")),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(environmentAddress, "project",
						mockpermit.OtherProjectID),
					resource.TestCheckResourceAttr(environmentAddress, "environment",
						environmentID),
					m.CheckRequests(http.MethodPost, apiKeysPath,
						`{"organization_id": "`+mockpermit.OrganizationID+`",
						"object_type": "env", "access_level": "read",
						"project_id": "`+mockpermit.OtherProjectID+`",
						"environment_id": "`+environmentID+`"}`),
					checkReads(m, "/v2/projects/"+
						mockpermit.OtherProjectID+"/envs/"+environmentID, 1),
					checkReads(m, "/v2/projects/"+mockpermit.OtherProjectID, 0),
				),
			},
		},
	})
}

// TestAPIKeyChangesReplace checks that a change of any argument plans to replace
// the API key, as the API cannot change one, and that the replacement deletes the
// old key and creates a new one, with a new secret.
func TestAPIKeyChangesReplace(t *testing.T) {
	m := mockpermit.New(t, mockpermit.APIKeys)
	config := func(name, accessLevel string) string {
		return fmt.Sprintf(`
resource "permitio_api_key" "ci" {
  name         = %q
  object_type  = "org"
  access_level = %q
}
`, name, accessLevel)
	}
	replace := resource.ConfigPlanChecks{
		PreApply: []plancheck.PlanCheck{
			plancheck.ExpectResourceAction(organizationAddress,
				plancheck.ResourceActionDestroyBeforeCreate),
		},
	}

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{Config: config("ci", "read")},
			{
				Config:           config("ci", "write"),
				ConfigPlanChecks: replace,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(organizationAddress, "id",
						mockpermit.ObjectID(2)),
					resource.TestCheckResourceAttr(organizationAddress, "secret",
						secret(mockpermit.ObjectID(2))),
					m.CheckStored("api_keys/ci"),
				),
			},
			{
				Config:           config("build", "write"),
				ConfigPlanChecks: replace,
				Check:            m.CheckStored("api_keys/build"),
			},
		},
	})
}

// TestAPIKeyReadsTheSecret checks that a refresh reads the key's secret from the
// API, such as after a rotation outside Terraform, and that a refresh whose read
// fails reports the error.
func TestAPIKeyReadsTheSecret(t *testing.T) {
	m := mockpermit.New(t, mockpermit.APIKeys)
	config := `
resource "permitio_api_key" "ci" {
  name         = "ci"
  object_type  = "org"
  access_level = "read"
}
`
	// The mock's fake secret after a rotation.
	rotated := map[string]any{"secret": "permit_key_rotated"} //nolint:gosec // G101: fake.
	var stop func()

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{Config: config},
			{
				PreConfig: func() {
					m.SetStored("api_keys/ci", rotated)
				},
				Config: config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(organizationAddress,
							plancheck.ResourceActionNoop),
					},
				},
				Check: resource.TestCheckResourceAttr(organizationAddress, "secret",
					"permit_key_rotated"),
			},
			{
				PreConfig: func() {
					stop = m.FailRequests(http.MethodGet, apiKeysPath+"/"+mockpermit.ObjectID(1),
						http.StatusForbidden, 0)
				},
				Config: config,
				ExpectError: regexp.MustCompile(`Unable to read API key(?s:.*)` +
					`Unable to read API key "ci": 403 Forbidden`),
			},
			{
				PreConfig: func() { stop() },
				Config:    config,
			},
		},
	})
}

// TestAPIKeyScopeReadFails checks the errors of a create whose project or
// environment the API does not find, or whose read fails otherwise: none creates
// a key.
func TestAPIKeyScopeReadFails(t *testing.T) {
	tests := []struct {
		name, arguments string
		// fail is the path of the read that the mock fails with a 500, or "".
		fail string
		want string
	}{
		{
			name: "unknown project",
			arguments: `object_type = "project"
  project     = "missing"`,
			want: `Permit.io project not found(?s:.*)Unable to read project "missing": ` +
				`404 Not Found(?s:.*)has no project "missing" that the provider's API key ` +
				`can read`,
		},
		{
			name: "unknown environment",
			arguments: `object_type = "env"
  project     = "` + mockpermit.ProjectKey + `"
  environment = "missing"`,
			want: `Permit.io environment not found(?s:.*)has no environment "missing" ` +
				`in the project "` + mockpermit.ProjectKey + `"`,
		},
		{
			name: "failed project read",
			arguments: `object_type = "project"
  project     = "` + mockpermit.ProjectKey + `"`,
			fail: "/v2/projects/" + mockpermit.ProjectKey,
			want: `Unable to create API key(?s:.*)Unable to read project "` +
				mockpermit.ProjectKey + `": 500 Internal Server Error(?s:.*)The provider ` +
				`reads the project "` + mockpermit.ProjectKey + `" to send its ID`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := mockpermit.New(t, mockpermit.APIKeys)
			if tt.fail != "" {
				t.Cleanup(m.FailRequests(http.MethodGet, tt.fail,
					http.StatusInternalServerError, 0))
			}

			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: providerFactories,
				CheckDestroy:             m.CheckEmpty,
				Steps: []resource.TestStep{
					{
						Config: `
resource "permitio_api_key" "ci" {
  access_level = "read"
  ` + tt.arguments + `
}
`,
						ExpectError: regexp.MustCompile(strings.ReplaceAll(tt.want, " ", `\s+`)),
					},
				},
			})
			if got := len(m.Requests(http.MethodPost, apiKeysPath)); got != 0 {
				t.Errorf("sent %d creates of an API key, want none", got)
			}
		})
	}
}

// TestAPIKeyImportReadFails checks that an import fails with the error of the read
// of the imported key's project, which sets its key, and that the API key's
// state is not written.
func TestAPIKeyImportReadFails(t *testing.T) {
	m := mockpermit.New(t, mockpermit.APIKeys)
	var stop func()

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{Config: apiKeysConfig},
			{
				PreConfig: func() {
					stop = m.FailRequests(http.MethodGet, "/v2/projects/"+mockpermit.ProjectID,
						http.StatusInternalServerError, 0)
				},
				ResourceName:  environmentAddress,
				ImportState:   true,
				ImportStateId: mockpermit.ObjectID(3),
				ExpectError: regexp.MustCompile(`Unable to read API key(?s:.*)Unable to ` +
					`read project "` + mockpermit.ProjectID + `": 500`),
			},
			{
				PreConfig: func() {
					stop()
					stop = m.FailRequests(http.MethodGet, "/v2/projects/"+mockpermit.ProjectID+
						"/envs/"+mockpermit.EnvironmentID, http.StatusInternalServerError, 0)
				},
				ResourceName:  environmentAddress,
				ImportState:   true,
				ImportStateId: mockpermit.ObjectID(3),
				ExpectError: regexp.MustCompile(`Unable to read API key(?s:.*)Unable to ` +
					`read environment "` + mockpermit.EnvironmentID + `": 500`),
			},
			{
				PreConfig: func() { stop() },
				Config:    apiKeysConfig,
			},
		},
	})
}

// TestAPIKeyConfigValidation checks that project and environment are required or
// refused as object_type needs, before any request.
func TestAPIKeyConfigValidation(t *testing.T) {
	tests := []struct {
		name, arguments, want string
	}{
		{
			name: "organization key with a project",
			arguments: `object_type = "org"
  project     = "billing"`,
			want: `Unexpected project(?s:.*)belongs to the organization, which takes no project`,
		},
		{
			name: "organization key with an environment",
			arguments: `object_type = "org"
  environment = "dev"`,
			want: `Unexpected environment`,
		},
		{
			name:      "project key without a project",
			arguments: `object_type = "project"`,
			want:      `Missing project(?s:.*)belongs to a project, so it needs project`,
		},
		{
			name: "project key with an environment",
			arguments: `object_type = "project"
  project     = "billing"
  environment = "dev"`,
			want: `Unexpected environment(?s:.*)belongs to a project, which takes no environment`,
		},
		{
			name: "environment key without an environment",
			arguments: `object_type = "env"
  project     = "billing"`,
			want: `Missing environment(?s:.*)belongs to an environment, so it needs environment`,
		},
		{
			name: "environment key without a project",
			arguments: `object_type = "env"
  environment = "dev"`,
			want: `Missing project`,
		},
		{
			name:      "unknown object type",
			arguments: `object_type = "team"`,
			want:      `object_type value must be one of`,
		},
		{
			name: "no_access",
			arguments: `object_type  = "org"
  access_level = "no_access"`,
			want: `access_level value must be one of`,
		},
		{
			name: "empty name",
			arguments: `object_type = "org"
  name        = ""`,
			want: `Attribute name string length must be at least 1, got: 0`,
		},
		{
			name: "empty project",
			arguments: `object_type = "project"
  project     = ""`,
			want: `Attribute project string length must be at least 1, got: 0`,
		},
		{
			name: "empty environment",
			arguments: `object_type = "env"
  project     = "billing"
  environment = ""`,
			want: `Attribute environment string length must be at least 1, got: 0`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := mockpermit.New(t)
			access := `access_level = "read"`
			if strings.Contains(tt.arguments, "access_level") {
				access = ""
			}

			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: providerFactories,
				Steps: []resource.TestStep{
					{
						Config: `
resource "permitio_api_key" "ci" {
  ` + access + `
  ` + tt.arguments + `
}
`,
						PlanOnly:    true,
						ExpectError: regexp.MustCompile(strings.ReplaceAll(tt.want, " ", `\s+`)),
					},
				},
			})
			if got := m.RequestsUnder(http.MethodPost, "/"); len(got) != 0 {
				t.Errorf("validation sent %d POST requests, want none", len(got))
			}
		})
	}
}

// TestAPIKeyCreateAndDeleteFail checks that a create the API refuses reports which
// provider key can create one and stores nothing, and that a delete that fails
// with an error other than 404 reports it and keeps the key in the state.
func TestAPIKeyCreateAndDeleteFail(t *testing.T) {
	m := mockpermit.New(t, mockpermit.APIKeys)
	config := `
resource "permitio_api_key" "ci" {
  name         = "ci"
  object_type  = "org"
  access_level = "read"
}
`
	var stop func()

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				PreConfig: func() {
					stop = m.FailRequests(http.MethodPost, apiKeysPath, http.StatusForbidden, 0)
				},
				Config: config,
				ExpectError: regexp.MustCompile(`Unable to create API key(?s:.*)Unable to ` +
					`create API key "ci": 403 Forbidden(?s:.*)Creating\s+an\s+API\s+key\s+` +
					`needs\s+a\s+provider\s+API\s+key\s+with\s+the\s+admin`),
			},
			{
				PreConfig: func() {
					stop()
					if keys := m.StoredKeys(); len(keys) != 0 {
						t.Errorf("stored API keys %v after the refused create, want none", keys)
					}
				},
				Config: config,
			},
			{
				PreConfig: func() {
					stop = m.FailRequests(http.MethodDelete,
						apiKeysPath+"/"+mockpermit.ObjectID(1), http.StatusInternalServerError, 0)
				},
				Config: `# The API key is removed from the configuration.`,
				ExpectError: regexp.MustCompile(`Unable to delete API key(?s:.*)Unable to ` +
					`delete API key "ci": 500 Internal Server Error`),
			},
			{
				PreConfig: func() { stop() },
				Config:    config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(organizationAddress,
							plancheck.ResourceActionNoop),
					},
				},
			},
		},
	})
}

// environmentKeyConfig is a key of an environment named by the expressions project
// and environment, after the other HCL in extra.
func environmentKeyConfig(extra, project, environment string) string {
	return extra + `
resource "permitio_api_key" "pdp" {
  name         = "pdp"
  object_type  = "env"
  project      = ` + project + `
  environment  = ` + environment + `
  access_level = "read"
}
`
}

// TestAPIKeyScopeKeyOrIDUpdatesOnlyTheState imports a key of an environment, which
// sets the keys of its project and environment, and checks that a configuration
// that names them by ID, or by a mix of key and ID, updates only the state: the
// plan reads both forms and finds the same IDs, and the apply sends no request. It
// checks that a plan whose read fails reports the error and plans nothing.
func TestAPIKeyScopeKeyOrIDUpdatesOnlyTheState(t *testing.T) {
	m := mockpermit.New(t, mockpermit.APIKeys)
	id := createOutsideTerraform(t, m, `{"organization_id": "`+mockpermit.OrganizationID+
		`", "name": "pdp", "object_type": "env", "access_level": "read", "project_id": "`+
		mockpermit.ProjectID+`", "environment_id": "`+mockpermit.EnvironmentID+`"}`)
	byKey := environmentKeyConfig("", `"`+mockpermit.ProjectKey+`"`,
		`"`+mockpermit.EnvironmentKey+`"`)
	byID := environmentKeyConfig("", `"`+mockpermit.ProjectID+`"`,
		`"`+mockpermit.EnvironmentID+`"`)
	mixed := environmentKeyConfig("", `"`+mockpermit.ProjectID+`"`,
		`"`+mockpermit.EnvironmentKey+`"`)
	update := resource.ConfigPlanChecks{
		PreApply: []plancheck.PlanCheck{
			plancheck.ExpectResourceAction(environmentAddress,
				plancheck.ResourceActionUpdate),
		},
	}
	checkScope := func(project, environment string) resource.TestCheckFunc {
		return resource.ComposeAggregateTestCheckFunc(
			checkAPIKey(environmentAddress, id, map[string]string{
				"project": project, "environment": environment,
			}),
			m.CheckStored("api_keys/pdp"),
		)
	}
	var stop func()

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				ResourceName:       environmentAddress,
				ImportState:        true,
				ImportStateId:      id,
				ImportStatePersist: true,
				Config:             byID,
				ImportStateCheck: func(states []*terraform.InstanceState) error {
					if len(states) != 1 ||
						states[0].Attributes["project"] != mockpermit.ProjectKey ||
						states[0].Attributes["environment"] != mockpermit.EnvironmentKey {
						return fmt.Errorf("the import set %v, want the keys of the "+
							"project and environment", states)
					}
					return nil
				},
			},
			{
				Config:           byID,
				ConfigPlanChecks: update,
				Check:            checkScope(mockpermit.ProjectID, mockpermit.EnvironmentID),
			},
			{
				PreConfig: func() {
					stop = m.FailRequests(http.MethodGet, "/v2/projects/"+mockpermit.ProjectID+
						"/envs/"+mockpermit.EnvironmentKey, http.StatusInternalServerError, 0)
				},
				Config: mixed,
				ExpectError: regexp.MustCompile(`Unable to plan API key(?s:.*)Unable to ` +
					`read environment "` + mockpermit.EnvironmentKey + `": 500`),
			},
			{
				PreConfig:        func() { stop() },
				Config:           mixed,
				ConfigPlanChecks: update,
				Check:            checkScope(mockpermit.ProjectID, mockpermit.EnvironmentKey),
			},
			{
				Config:           byKey,
				ConfigPlanChecks: update,
				Check:            checkScope(mockpermit.ProjectKey, mockpermit.EnvironmentKey),
			},
		},
	})

	if got := len(m.Requests(http.MethodPost, apiKeysPath)); got != 1 {
		t.Errorf("sent %d creates of an API key, want only the one outside Terraform", got)
	}
}

// createOutsideTerraform creates the API key in body in the mock the way a client
// other than Terraform would, and returns its ID.
func createOutsideTerraform(t *testing.T, m *mockpermit.Server, body string) string {
	t.Helper()
	request, err := http.NewRequest(http.MethodPost, m.URL+apiKeysPath,
		strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer "+mockpermit.APIKey)
	request.Header.Set("Content-Type", "application/json")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	var created struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(response.Body).Decode(&created); err != nil ||
		response.StatusCode != http.StatusOK || created.ID == "" {
		t.Fatalf("the mock answered %d to the create of an API key (%v)",
			response.StatusCode, err)
	}
	return created.ID
}

// TestAPIKeyMoveReplaces checks that a plan replaces a key of an environment that
// the configuration moves to an environment that does not exist yet, which the
// plan's read does not find, or names with a value known only during the apply.
func TestAPIKeyMoveReplaces(t *testing.T) {
	m := mockpermit.New(t, mockpermit.APIKeys, mockpermit.Environments)
	environments := `
resource "permitio_environment" "next" {
  project = "` + mockpermit.ProjectKey + `"
  key     = "next"
  name    = "Next"
}
`
	later := environments + `
resource "permitio_environment" "later" {
  project = "` + mockpermit.ProjectKey + `"
  key     = "later"
  name    = "Later"
}
`
	replace := resource.ConfigPlanChecks{
		PreApply: []plancheck.PlanCheck{
			plancheck.ExpectResourceAction(environmentAddress,
				plancheck.ResourceActionDestroyBeforeCreate),
		},
	}

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: environmentKeyConfig("", `"`+mockpermit.ProjectKey+`"`,
					`"`+mockpermit.EnvironmentKey+`"`),
			},
			{
				Config: environmentKeyConfig(environments, `"`+mockpermit.ProjectKey+`"`,
					"permitio_environment.next.key"),
				ConfigPlanChecks: replace,
				Check: resource.TestCheckResourceAttr(environmentAddress, "environment",
					"next"),
			},
			{
				Config: environmentKeyConfig(later, `"`+mockpermit.ProjectKey+`"`,
					"permitio_environment.later.id"),
				ConfigPlanChecks: replace,
				Check: resource.TestCheckResourceAttrPair(environmentAddress, "environment",
					"permitio_environment.later", "id"),
			},
		},
	})
}

// TestAPIKeyReplacementReadsNoScope checks that a plan that replaces a key of a
// project anyway, for a change of its name, access level or object type, does not
// read the project that the state names to compare it with the configuration's.
func TestAPIKeyReplacementReadsNoScope(t *testing.T) {
	m := mockpermit.New(t, mockpermit.APIKeys)
	config := func(name, objectType, project, accessLevel string) string {
		environment := ""
		if objectType == "env" {
			environment = `environment  = "` + mockpermit.EnvironmentKey + `"`
		}
		return fmt.Sprintf(`
resource "permitio_api_key" "deploy" {
  name         = %q
  object_type  = %q
  project      = %q
  %s
  access_level = %q
}
`, name, objectType, project, environment, accessLevel)
	}
	replace := resource.ConfigPlanChecks{
		PreApply: []plancheck.PlanCheck{
			plancheck.ExpectResourceAction(projectAddress,
				plancheck.ResourceActionDestroyBeforeCreate),
		},
	}
	var before int
	// countReads records the reads of the project at path so far, and noNewReads
	// checks that the step sent no other.
	countReads := func(path string) func() {
		return func() { before = len(m.Requests(http.MethodGet, path)) }
	}
	noNewReads := func(path string) resource.TestCheckFunc {
		return func(*terraform.State) error {
			if got := len(m.Requests(http.MethodGet, path)); got != before {
				return fmt.Errorf("GET %s: got %d requests, want %d", path, got, before)
			}
			return nil
		}
	}
	projectByKey := "/v2/projects/" + mockpermit.ProjectKey
	projectByID := "/v2/projects/" + mockpermit.ProjectID

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{Config: config("deploy", "project", mockpermit.ProjectKey, "write")},
			{
				PreConfig:        countReads(projectByKey),
				Config:           config("build", "project", mockpermit.ProjectID, "write"),
				ConfigPlanChecks: replace,
				Check:            noNewReads(projectByKey),
			},
			{
				PreConfig:        countReads(projectByID),
				Config:           config("build", "project", mockpermit.ProjectKey, "read"),
				ConfigPlanChecks: replace,
				Check:            noNewReads(projectByID),
			},
			{
				PreConfig:        countReads(projectByKey),
				Config:           config("build", "env", mockpermit.ProjectID, "read"),
				ConfigPlanChecks: replace,
				Check:            noNewReads(projectByKey),
			},
		},
	})
}
