package environments_test

import (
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
	address = "permitio_environment.staging"
	// The environments of the mock's project and of its other project.
	environmentsPath      = "/v2/projects/" + mockpermit.ProjectID + "/envs"
	otherEnvironmentsPath = "/v2/projects/" + mockpermit.OtherProjectID + "/envs"
)

// stagingConfig returns the staging environment with arguments, which set its
// project, description and custom branch name.
func stagingConfig(arguments string) string {
	return fmt.Sprintf(`
resource "permitio_environment" "staging" {
  key  = "staging"
  name = "Staging"
  %s
}
`, arguments)
}

// TestEnvironmentCreateUpdateImportDestroy creates an environment with a
// project-level API key and no environment in the provider, in the provider's
// project, updates it, clearing the description and custom branch name it no
// longer sets, imports it by its key and by the IDs of its project and itself, and
// destroys it.
func TestEnvironmentCreateUpdateImportDestroy(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Environments)
	m.SetKeyLevel(mockpermit.ProjectLevel)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: stagingConfig(`
  description        = "Before production"
  custom_branch_name = "release-staging"`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "id", mockpermit.ObjectID(1)),
					resource.TestCheckResourceAttr(address, "project", mockpermit.ProjectID),
					resource.TestCheckResourceAttr(address, "project_id", mockpermit.ProjectID),
					resource.TestCheckResourceAttr(address, "organization_id",
						mockpermit.OrganizationID),
					resource.TestCheckResourceAttr(address, "description", "Before production"),
					resource.TestCheckResourceAttr(address, "custom_branch_name",
						"release-staging"),
					resource.TestCheckResourceAttr(address, "created_at",
						"2026-01-01T00:00:00Z"),
					resource.TestCheckResourceAttr(address, "updated_at",
						"2026-01-01T00:00:00Z"),
					m.CheckRequests(http.MethodPost, environmentsPath, `{"key": "staging",
						"name": "Staging", "description": "Before production",
						"custom_branch_name": "release-staging"}`),
				),
			},
			{
				Config: `
resource "permitio_environment" "staging" {
  key  = "staging"
  name = "Stage"
}
`,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "name", "Stage"),
					resource.TestCheckNoResourceAttr(address, "description"),
					resource.TestCheckNoResourceAttr(address, "custom_branch_name"),
					resource.TestCheckResourceAttr(address, "project", mockpermit.ProjectID),
					m.CheckRequests(http.MethodPatch, environmentsPath+"/"+mockpermit.ObjectID(1),
						`{"name": "Stage", "description": null, "custom_branch_name": null}`),
				),
			},
			{
				ResourceName:      address,
				ImportState:       true,
				ImportStateId:     "staging",
				ImportStateVerify: true,
			},
			{
				ResourceName:      address,
				ImportState:       true,
				ImportStateId:     mockpermit.ProjectID + ":" + mockpermit.ObjectID(1),
				ImportStateVerify: true,
			},
		},
	})

	deletes := m.Requests(http.MethodDelete, environmentsPath+"/"+mockpermit.ObjectID(1))
	if got := len(deletes); got != 1 {
		t.Errorf("destroy sent %d deletes of the environment, want 1", got)
	}
}

// TestEnvironmentRecreatedWithTheSameKey replaces an environment with one of the
// same key, then updates and destroys the new one. The API resolves an environment
// named by key through a cache that a delete does not clear, so for an hour an
// update or a delete by the key answers 404 for the old environment; the provider
// sends both by ID, so the update reaches the new environment and the destroy
// deletes it instead of taking the 404 as already deleted.
func TestEnvironmentRecreatedWithTheSameKey(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Environments)
	m.SetKeyLevel(mockpermit.ProjectLevel)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{Config: stagingConfig("")},
			{
				Config: stagingConfig(""),
				Taint:  []string{address},
				Check:  resource.TestCheckResourceAttr(address, "id", mockpermit.ObjectID(2)),
			},
			{
				Config: stagingConfig(`description = "Recreated"`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "description", "Recreated"),
					m.CheckRequests(http.MethodPatch,
						environmentsPath+"/"+mockpermit.ObjectID(2),
						`{"name": "Staging", "description": "Recreated",
						"custom_branch_name": null}`),
				),
			},
		},
	})
}

// TestEnvironmentProjectByKeyOrID creates an environment in the project that its
// project argument names by ID, and checks that naming the same project by key
// updates it in place, after a read of the environment in the project by key, as
// does naming it by its ID in another form, without a read, while naming another
// project replaces it, after a read of that project. It also imports it by the key
// of its project and its own key.
func TestEnvironmentProjectByKeyOrID(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Environments)
	otherByKeyPath := "/v2/projects/" + mockpermit.OtherProjectKey + "/envs"
	upperOtherProjectID := strings.ToUpper(mockpermit.OtherProjectID)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: stagingConfig(`project = "` + mockpermit.OtherProjectID + `"`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "project",
						mockpermit.OtherProjectID),
					resource.TestCheckResourceAttr(address, "project_id",
						mockpermit.OtherProjectID),
					m.CheckRequests(http.MethodPost, otherEnvironmentsPath,
						`{"key": "staging", "name": "Staging"}`),
				),
			},
			{
				Config: stagingConfig(`project = "` + mockpermit.OtherProjectKey + `"`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "id", mockpermit.ObjectID(1)),
					resource.TestCheckResourceAttr(address, "project",
						mockpermit.OtherProjectKey),
					// Terraform plans the change twice, for the plan and for the apply,
					// and the update reads the environment once more before it sends.
					checkRequestCount(m, http.MethodGet,
						otherByKeyPath+"/"+mockpermit.ObjectID(1), 3),
				),
			},
			{
				// The same ID in another form needs no read.
				Config: stagingConfig(`project = "` + upperOtherProjectID + `"`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "id", mockpermit.ObjectID(1)),
					resource.TestCheckResourceAttr(address, "project", upperOtherProjectID),
					checkRequestCount(m, http.MethodGet,
						otherByKeyPath+"/"+mockpermit.ObjectID(1), 3),
				),
			},
			{
				Config: stagingConfig(`project = "` + mockpermit.ProjectKey + `"`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address,
							plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "id", mockpermit.ObjectID(2)),
					resource.TestCheckResourceAttr(address, "project_id", mockpermit.ProjectID),
					m.CheckStored("environments/"+mockpermit.ProjectKey+":staging"),
					// The apply creates the new environment without planning it again.
					checkRequestCount(m, http.MethodGet, "/v2/projects/"+mockpermit.ProjectKey,
						1),
				),
			},
			{
				ResourceName:      address,
				ImportState:       true,
				ImportStateId:     mockpermit.ProjectKey + ":staging",
				ImportStateVerify: true,
			},
		},
	})

	m.AssertRoutesHit(mockpermit.Environments)
}

// TestEnvironmentProjectUnknownAtPlan names as the project of an environment the
// project of another environment, which the same apply replaces, so that the
// project is unknown at plan. Terraform plans an update, not a replacement, which
// would delete everything in the environment: when the project turns out to be
// the environment's own, the apply updates it in place.
func TestEnvironmentProjectUnknownAtPlan(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Environments)
	qaConfig := func(key string) string {
		return `
resource "permitio_environment" "qa" {
  project = "` + mockpermit.ProjectKey + `"
  key     = "` + key + `"
  name    = "QA"
}
`
	}

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: stagingConfig(`project = "`+mockpermit.ProjectKey+`"`) +
					qaConfig("qa"),
			},
			{
				Config: stagingConfig(`project = permitio_environment.qa.project_id`) +
					qaConfig("quality"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectUnknownValue(address, tfjsonpath.New("project")),
						plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "project", mockpermit.ProjectID),
					m.CheckStored("environments/"+mockpermit.ProjectKey+":quality",
						"environments/"+mockpermit.ProjectKey+":staging"),
					checkRequestCount(m, http.MethodDelete, environmentsPath+"/staging", 0),
				),
			},
		},
	})
}

// TestEnvironmentProjectUnknownAtPlanMoves moves an environment to the project of
// another environment that the same apply creates. Its project is unknown at plan,
// so Terraform plans an update. Once the project is known to be another, the plan
// during the apply replaces the environment, and Terraform fails the apply without
// changing it, because the planned action changed. The next plan replaces it.
func TestEnvironmentProjectUnknownAtPlanMoves(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Environments)
	config := stagingConfig(`project = permitio_environment.qa.project_id`) + `
resource "permitio_environment" "qa" {
  project = "` + mockpermit.OtherProjectKey + `"
  key     = "qa"
  name    = "QA"
}
`

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{Config: stagingConfig(`project = "` + mockpermit.ProjectKey + `"`)},
			{
				Config: config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectUnknownValue(address, tfjsonpath.New("project")),
						plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate),
					},
				},
				ExpectError: regexp.MustCompile(`(?s)Provider produced inconsistent final plan.*` +
					`changed the planned action from\s+Update to DeleteThenCreate`),
			},
			{
				PreConfig: func() {
					for _, method := range []string{http.MethodPatch, http.MethodDelete} {
						if got := m.RequestsUnder(method, environmentsPath); len(got) != 0 {
							t.Errorf("the failed apply sent %d %s requests to the environment, "+
								"want none", len(got), method)
						}
					}
				},
				Config: config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address,
							plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "project", mockpermit.OtherProjectID),
					m.CheckStored("environments/"+mockpermit.OtherProjectKey+":qa",
						"environments/"+mockpermit.OtherProjectKey+":staging"),
				),
			},
		},
	})
}

// TestEnvironmentUnknownProjectFailsTheApply moves an environment to a project
// that does not exist. The plan warns on project and plans an update, as the apply
// could create the project; the apply then fails with an error on project before
// it sends any change, so that nothing is moved, deleted or stored.
func TestEnvironmentUnknownProjectFailsTheApply(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Environments)
	missing := stagingConfig(`project = "missing-project"
  description = "Moved"`)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{Config: stagingConfig(`project = "` + mockpermit.ProjectKey + `"`)},
			{
				Config: missing,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate),
					},
				},
				ExpectError: regexp.MustCompile(`(?s)Permit.io project not found.*` +
					`"missing-project".*404.*stays in its project`),
			},
			{
				PreConfig: func() {
					for _, method := range []string{http.MethodPatch, http.MethodDelete} {
						if got := m.RequestsUnder(method, "/v2/projects/"); len(got) != 0 {
							t.Errorf("the failed apply sent %d %s requests, want none",
								len(got), method)
						}
					}
				},
				Config: stagingConfig(`project = "` + mockpermit.ProjectKey + `"`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "project", mockpermit.ProjectKey),
					resource.TestCheckNoResourceAttr(address, "description"),
					m.CheckStored("environments/"+mockpermit.ProjectKey+":staging"),
				),
			},
		},
	})
}

// TestEnvironmentFollowsTheProviderProject manages an environment that leaves its
// project out with an organization-level API key: it is created in the project the
// provider names, replaced when the provider names another, and kept where it is
// when the provider names none.
func TestEnvironmentFollowsTheProviderProject(t *testing.T) {
	m := mockpermit.New(t, mockpermit.ScopeLookups, mockpermit.Environments)
	m.SetKeyLevel(mockpermit.OrganizationLevel)
	t.Setenv("PERMITIO_PROJECT", mockpermit.ProjectKey)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: stagingConfig(""),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "project", mockpermit.ProjectID),
					m.CheckStored("environments/"+mockpermit.ProjectKey+":staging"),
				),
			},
			{
				PreConfig: func() { t.Setenv("PERMITIO_PROJECT", mockpermit.OtherProjectKey) },
				Config:    stagingConfig(""),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address,
							plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "project", mockpermit.OtherProjectID),
					resource.TestCheckResourceAttr(address, "project_id",
						mockpermit.OtherProjectID),
					m.CheckStored("environments/"+mockpermit.OtherProjectKey+":staging"),
				),
			},
			{
				PreConfig: func() { t.Setenv("PERMITIO_PROJECT", mockpermit.OtherProjectID) },
				Config:    stagingConfig(""),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
			{
				PreConfig: func() { t.Setenv("PERMITIO_PROJECT", "") },
				Config:    stagingConfig(`description = "Kept in its project"`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "project", mockpermit.OtherProjectID),
					m.CheckStoredJSON("environments/"+mockpermit.OtherProjectKey+":staging",
						"description", `"Kept in its project"`),
				),
			},
		},
	})
}

// TestEnvironmentNeedsAProject plans an environment without a project with an
// organization-level API key and no project in the provider, and checks that the
// plan fails with an error that says where to set one.
func TestEnvironmentNeedsAProject(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Environments)
	m.SetKeyLevel(mockpermit.OrganizationLevel)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		Steps: []resource.TestStep{
			{
				Config:      stagingConfig(""),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`Missing Permit.io project`),
			},
		},
	})
	if got := m.RequestsUnder(http.MethodPost, "/v2/projects/"); len(got) != 0 {
		t.Errorf("the failed plan sent %d creates, want none", len(got))
	}
}

// TestEnvironmentProjectReadErrorFailsThePlan moves an environment to a project it
// names by key, and fails the read of the environment in it, or of the project,
// that tell whether that is its own project, another one or none: the plan fails
// instead of replacing the environment.
func TestEnvironmentProjectReadErrorFailsThePlan(t *testing.T) {
	tests := []struct {
		name, path, wantError string
	}{
		{
			name: "environment",
			path: "/v2/projects/" + mockpermit.ProjectKey + "/envs/" + mockpermit.ObjectID(1),
			wantError: `(?s)Unable to read environment.*403 Forbidden.*in the project "` +
				mockpermit.ProjectKey + `"`,
		},
		{
			name: "project", path: "/v2/projects/" + mockpermit.ProjectKey,
			wantError: `(?s)Unable to read project.*403 Forbidden.*before it moves\s+the\s+` +
				`environment "staging"`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := mockpermit.New(t, mockpermit.Environments)
			var stop func()

			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: providerFactories,
				CheckDestroy:             m.CheckEmpty,
				Steps: []resource.TestStep{
					{Config: stagingConfig(`project = "` + mockpermit.OtherProjectID + `"`)},
					{
						PreConfig: func() {
							stop = m.FailRequests(http.MethodGet, tt.path, http.StatusForbidden, 0)
						},
						Config:      stagingConfig(`project = "` + mockpermit.ProjectKey + `"`),
						ExpectError: regexp.MustCompile(tt.wantError),
					},
				},
			})
			stop()
		})
	}
}

// TestEnvironmentInvalidArguments plans environments with keys and projects at the
// edges of their forms: the plan fails on each invalid one, before any request,
// and plans the create of each valid one.
func TestEnvironmentInvalidArguments(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Environments)
	const keyError = `Attribute key must hold only letters, digits, - and _`
	tests := []struct {
		name, key, project string
		// wantError is "" for arguments that are valid.
		wantError string
	}{
		{name: "a key with a space", key: "staging eu", wantError: keyError},
		{name: "a key with a colon", key: "billing:staging", wantError: keyError},
		{name: "a key with - and _", key: "Staging-EU_2"},
		{
			name: "an empty project", key: "staging", project: `project = ""`,
			wantError: `Attribute project string length must be at least 1`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			step := resource.TestStep{
				Config: strings.Replace(stagingConfig(tt.project), `key  = "staging"`,
					fmt.Sprintf("key  = %q", tt.key), 1),
				PlanOnly: true,
			}
			if tt.wantError == "" {
				step.ExpectNonEmptyPlan = true
			} else {
				step.ExpectError = regexp.MustCompile(
					strings.ReplaceAll(regexp.QuoteMeta(tt.wantError), " ", `\s+`))
			}
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: providerFactories,
				Steps:                    []resource.TestStep{step},
			})
		})
	}
	if got := m.RequestsUnder(http.MethodPost, "/v2/projects/"); len(got) != 0 {
		t.Errorf("the plans sent %d creates, want none", len(got))
	}
}

// checkRequestCount checks that the mock received want requests with method and
// path so far.
func checkRequestCount(m *mockpermit.Server, method, path string,
	want int,
) resource.TestCheckFunc {
	return func(*terraform.State) error {
		if got := len(m.Requests(method, path)); got != want {
			return fmt.Errorf("%s %s: got %d requests, want %d", method, path, got, want)
		}
		return nil
	}
}
