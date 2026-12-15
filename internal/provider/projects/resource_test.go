package projects_test

import (
	"cmp"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
	"github.com/permitio/terraform-provider-permit-io/internal/provider"
)

var providerFactories = map[string]func() (tfprotov6.ProviderServer, error){
	"permitio": providerserver.NewProtocol6WithError(provider.New("test")()),
}

const (
	address = "permitio_project.billing"
	// environmentAddress is the address of an environment in the project.
	environmentAddress = "permitio_environment.staging"
	projectsPath       = "/v2/projects"
	billingPath        = projectsPath + "/billing"
)

// billingConfig returns the billing project with arguments, which set its
// description and URN namespace.
func billingConfig(arguments string) string {
	return fmt.Sprintf(`
resource "permitio_project" "billing" {
  key  = "billing"
  name = "Billing"
  %s
}
`, arguments)
}

// TestProjectCreateUpdateImportDestroy creates a project with an
// organization-level API key and no project or environment in the provider,
// without environments, updates it, clearing the description it no longer sets and
// keeping the URN namespace it no longer sets, imports it by its key and by its
// ID, and destroys it.
func TestProjectCreateUpdateImportDestroy(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Projects)
	m.SetKeyLevel(mockpermit.OrganizationLevel)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: billingConfig(`
  description   = "Invoices and payments"
  urn_namespace = "billing-eu"`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "id", mockpermit.ObjectID(1)),
					resource.TestCheckResourceAttr(address, "key", "billing"),
					resource.TestCheckResourceAttr(address, "name", "Billing"),
					resource.TestCheckResourceAttr(address, "description",
						"Invoices and payments"),
					resource.TestCheckResourceAttr(address, "urn_namespace", "billing-eu"),
					resource.TestCheckResourceAttr(address, "organization_id",
						mockpermit.OrganizationID),
					resource.TestCheckResourceAttr(address, "created_at",
						"2026-01-01T00:00:00Z"),
					resource.TestCheckResourceAttr(address, "updated_at",
						"2026-01-01T00:00:00Z"),
					m.CheckRequests(http.MethodPost, projectsPath, `{"key": "billing",
						"name": "Billing", "description": "Invoices and payments",
						"urn_namespace": "billing-eu", "initial_environments": []}`),
				),
			},
			{
				Config: `
resource "permitio_project" "billing" {
  key  = "billing"
  name = "Payments"
}
`,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "name", "Payments"),
					resource.TestCheckNoResourceAttr(address, "description"),
					resource.TestCheckResourceAttr(address, "urn_namespace", "billing-eu"),
					resource.TestCheckResourceAttr(address, "id", mockpermit.ObjectID(1)),
					m.CheckRequests(http.MethodPatch, billingPath,
						`{"name": "Payments", "description": null}`),
				),
			},
			{
				ResourceName:      address,
				ImportState:       true,
				ImportStateId:     "billing",
				ImportStateVerify: true,
			},
			{
				ResourceName:      address,
				ImportState:       true,
				ImportStateId:     mockpermit.ObjectID(1),
				ImportStateVerify: true,
			},
		},
	})

	if got := len(m.Requests(http.MethodDelete, billingPath)); got != 1 {
		t.Errorf("destroy sent %d deletes of the project, want 1", got)
	}
	m.AssertRoutesHit(mockpermit.Projects)
}

// TestProjectURNNamespace creates a project without a URN namespace, which the
// create leaves out and the state holds as null with nothing more to plan, then
// sets one, which replaces the project, as the API cannot change it.
func TestProjectURNNamespace(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Projects)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: billingConfig(""),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckNoResourceAttr(address, "urn_namespace"),
					resource.TestCheckNoResourceAttr(address, "description"),
					m.CheckRequests(http.MethodPost, projectsPath, `{"key": "billing",
						"name": "Billing", "initial_environments": []}`),
				),
			},
			{
				Config: billingConfig(""),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
			{
				Config: billingConfig(`urn_namespace = "billing"`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address,
							plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "urn_namespace", "billing"),
					resource.TestCheckResourceAttr(address, "id", mockpermit.ObjectID(2)),
				),
			},
		},
	})
}

// TestProjectWithEnvironments creates a project and an environment in it, which
// names the project by key, with an organization-level API key. It then replaces
// the project, which deletes the environment in Permit: the plan after the apply
// creates the environment again, and the next apply does. Destroy deletes both.
func TestProjectWithEnvironments(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Projects, mockpermit.Environments)
	m.SetKeyLevel(mockpermit.OrganizationLevel)
	environment := `
resource "permitio_environment" "staging" {
  project = permitio_project.billing.key
  key     = "staging"
  name    = "Staging"
}
`
	config := billingConfig("") + environment
	replaced := billingConfig(`urn_namespace = "billing-eu"`) + environment

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: config,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrPair("permitio_environment.staging",
						"project_id", address, "id"),
					m.CheckStored("environments/billing:staging", "projects/billing"),
				),
			},
			{
				Config: replaced,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address,
							plancheck.ResourceActionDestroyBeforeCreate),
						plancheck.ExpectResourceAction("permitio_environment.staging",
							plancheck.ResourceActionNoop),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction("permitio_environment.staging",
							plancheck.ResourceActionCreate),
					},
				},
				ExpectNonEmptyPlan: true,
				Check:              m.CheckStored("projects/billing"),
			},
			{
				Config: replaced,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrPair("permitio_environment.staging",
						"project_id", address, "id"),
					m.CheckStored("environments/billing:staging", "projects/billing"),
				),
			},
		},
	})
}

// TestProjectKeyChangeWithEnvironment changes the key of a project that an
// environment names by key, which replaces the project and moves the environment
// to a project that does not exist at plan. The plan warns on the environment's
// project and plans an update instead of failing. Once the apply has created the
// project, Terraform plans the environment again, gets a replacement, and fails
// the apply because the planned action changed. The next apply creates the
// environment in the new project.
func TestProjectKeyChangeWithEnvironment(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Projects, mockpermit.Environments)
	m.SetKeyLevel(mockpermit.OrganizationLevel)
	environment := `
resource "permitio_environment" "staging" {
  project = permitio_project.billing.key
  key     = "staging"
  name    = "Staging"
}
`
	renamed := strings.Replace(billingConfig(""), `key  = "billing"`, `key  = "billing2"`, 1) +
		environment

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{Config: billingConfig("") + environment},
			{
				Config: renamed,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address,
							plancheck.ResourceActionDestroyBeforeCreate),
						plancheck.ExpectResourceAction(environmentAddress,
							plancheck.ResourceActionUpdate),
					},
				},
				ExpectError: regexp.MustCompile(`(?s)Provider produced inconsistent final plan.*` +
					`changed the planned action from\s+Update to DeleteThenCreate`),
			},
			{
				Config: renamed,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(environmentAddress,
							plancheck.ResourceActionCreate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrPair(environmentAddress, "project_id",
						address, "id"),
					m.CheckStored("environments/billing2:staging", "projects/billing2"),
				),
			},
		},
	})
}

// TestProjectReplacedWithEnvironmentByID replaces a project that an environment
// names by ID. The ID is unknown at plan, so Terraform plans an update of the
// environment. The replacement deletes the environment in Permit, and once the
// apply knows the new ID, Terraform plans a replacement and fails the apply,
// because the planned action changed. The next apply creates the environment in
// the new project.
func TestProjectReplacedWithEnvironmentByID(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Projects, mockpermit.Environments)
	m.SetKeyLevel(mockpermit.OrganizationLevel)
	environment := `
resource "permitio_environment" "staging" {
  project = permitio_project.billing.id
  key     = "staging"
  name    = "Staging"
}
`
	replaced := billingConfig(`urn_namespace = "billing-eu"`) + environment

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{Config: billingConfig("") + environment},
			{
				Config: replaced,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(environmentAddress,
							plancheck.ResourceActionUpdate),
					},
				},
				ExpectError: regexp.MustCompile(`(?s)Provider produced inconsistent final plan.*` +
					`changed the planned action from\s+Update to DeleteThenCreate`),
			},
			{
				Config: replaced,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrPair(environmentAddress, "project_id",
						address, "id"),
					m.CheckStored("environments/billing:staging", "projects/billing"),
				),
			},
		},
	})
}

// TestProjectReplacedWithEnvironmentReplaceTriggered replaces a project, by a new
// URN namespace and then by a new key, that an environment names by ID and
// replaces itself with, through replace_triggered_by, as the project's description
// advises: each apply replaces the environment with the project, in one apply.
func TestProjectReplacedWithEnvironmentReplaceTriggered(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Projects, mockpermit.Environments)
	m.SetKeyLevel(mockpermit.OrganizationLevel)
	environment := `
resource "permitio_environment" "staging" {
  project = permitio_project.billing.id
  key     = "staging"
  name    = "Staging"

  lifecycle {
    replace_triggered_by = [permitio_project.billing.id]
  }
}
`
	namespaced := billingConfig(`urn_namespace = "billing-eu"`)
	renamed := strings.Replace(namespaced, `key  = "billing"`, `key  = "billing2"`, 1)
	replacedBoth := []plancheck.PlanCheck{
		plancheck.ExpectResourceAction(address, plancheck.ResourceActionDestroyBeforeCreate),
		plancheck.ExpectResourceAction(environmentAddress,
			plancheck.ResourceActionDestroyBeforeCreate),
	}

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{Config: billingConfig("") + environment},
			{
				Config:           namespaced + environment,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: replacedBoth},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrPair(environmentAddress, "project_id",
						address, "id"),
					m.CheckStored("environments/billing:staging", "projects/billing"),
				),
			},
			{
				Config:           renamed + environment,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: replacedBoth},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrPair(environmentAddress, "project_id",
						address, "id"),
					m.CheckStored("environments/billing2:staging", "projects/billing2"),
				),
			},
		},
	})
}

// TestProjectInvalidArguments plans projects with keys and URN namespaces at the
// edges of their forms: the plan fails on each invalid one, before any request,
// and plans the create of each valid one.
func TestProjectInvalidArguments(t *testing.T) {
	mockpermit.New(t)
	const keyError = `Attribute key must hold only letters, digits, - and _`
	const namespaceError = `must start with at least two lower-case letters, digits or -`
	tests := []struct {
		name, key, urnNamespace string
		// wantError is "" for arguments that are valid.
		wantError string
	}{
		{name: "a key with a space", key: "billing eu", wantError: keyError},
		{name: "a key with a colon", key: "billing:eu", wantError: keyError},
		{name: "a key with - and _", key: "Billing-EU_2"},
		{name: "a URN namespace of one character", urnNamespace: "a", wantError: namespaceError},
		{
			name: "a URN namespace with an upper-case start", urnNamespace: "Billing",
			wantError: namespaceError,
		},
		{name: "a URN namespace with -", urnNamespace: "billing-eu"},
		// The API matches the form at the start of the value only.
		{name: "a URN namespace that only starts with the form", urnNamespace: "billing.eu"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			key := cmp.Or(tt.key, "billing")
			arguments := ""
			if tt.urnNamespace != "" {
				arguments = fmt.Sprintf("urn_namespace = %q", tt.urnNamespace)
			}
			step := resource.TestStep{
				Config: strings.Replace(billingConfig(arguments), `key  = "billing"`,
					fmt.Sprintf("key  = %q", key), 1),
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
}

// TestProjectCreateConflict creates a project with the key of one that exists,
// and checks that the apply fails with the command that imports it.
func TestProjectCreateConflict(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Projects)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: `
resource "permitio_project" "existing" {
  key  = "` + mockpermit.ProjectKey + `"
  name = "Existing"
}
`,
				ExpectError: regexp.MustCompile(`(?s)Unable to create project.*409.*` +
					`terraform import permitio_project.<name>\s+"` + mockpermit.ProjectKey + `"`),
			},
		},
	})
}
