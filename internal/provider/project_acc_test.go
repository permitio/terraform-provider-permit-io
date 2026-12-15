package provider

import (
	"fmt"
	"net/http"
	"os"
	"slices"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// testAccProjectAddress is the address of TestAccOrgKeyProject's project.
const testAccProjectAddress = "permitio_project.test"

// TestAccOrgKeyProject checks against the Permit API, with the organization-level
// API key in PERMITIO_ORG_API_KEY and no project or environment in the provider,
// that permitio_project creates a project with a description and a URN namespace
// and without environments, to which a permitio_environment adds the only one;
// that an update renames it, clears the description it no longer sets and keeps
// the URN namespace it no longer sets; that it imports by key and by ID; and that
// destroy deletes the project and its environment.
func TestAccOrgKeyProject(t *testing.T) {
	key := acctest.RandomWithPrefix(testAccKeyPrefix)
	const address = testAccProjectAddress
	config := func(arguments string) string {
		return providerConfig + fmt.Sprintf(`
			resource "permitio_project" "test" {
				key = %q
				%s
			}

			resource "permitio_environment" "test" {
				project = permitio_project.test.key
				key     = "tfacc-env"
				name    = "Acceptance test environment"
			}`, key, arguments)
	}

	resource.Test(t, resource.TestCase{
		PreCheck: func() {
			apiKey := os.Getenv("PERMITIO_ORG_API_KEY")
			if apiKey == "" {
				t.Fatal("PERMITIO_ORG_API_KEY must be set to an organization-level API key " +
					"to run this acceptance test")
			}
			t.Setenv("PERMITIO_API_KEY", apiKey)
			t.Setenv("PERMITIO_PROJECT", "")
			t.Setenv("PERMITIO_ENVIRONMENT", "")
		},
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKeyLevelDestroy(t),
		Steps: []resource.TestStep{
			{
				Config: config(`
				name          = "Acceptance test"
				description   = "Created by TestAccOrgKeyProject"
				urn_namespace = "` + key + `"`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet(address, "id"),
					resource.TestCheckResourceAttrSet(address, "organization_id"),
					resource.TestCheckResourceAttr(address, "urn_namespace", key),
					resource.TestCheckResourceAttrPair("permitio_environment.test",
						"project_id", address, "id"),
					testAccCheckProject(t, testAccProject{
						name:         "Acceptance test",
						description:  "Created by TestAccOrgKeyProject",
						urnNamespace: key,
						environments: []string{"tfacc-env"},
					}),
				),
			},
			{
				Config: config(`name = "Acceptance test renamed"`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckNoResourceAttr(address, "description"),
					resource.TestCheckResourceAttr(address, "urn_namespace", key),
					testAccCheckProject(t, testAccProject{
						name:         "Acceptance test renamed",
						urnNamespace: key,
						environments: []string{"tfacc-env"},
					}),
				),
			},
			{
				ResourceName:      address,
				ImportState:       true,
				ImportStateId:     key,
				ImportStateVerify: true,
			},
			{
				ResourceName: address,
				ImportState:  true,
				ImportStateIdFunc: func(s *terraform.State) (string, error) {
					rs, ok := s.RootModule().Resources[address]
					if !ok {
						return "", fmt.Errorf("%s is not in the state", address)
					}
					return rs.Primary.ID, nil
				},
				ImportStateVerify: true,
			},
		},
	})
}

// testAccProject is what a project holds in Permit: its name, description and URN
// namespace, an empty one meaning none, and the keys of its environments, sorted.
type testAccProject struct {
	name, description, urnNamespace string
	environments                    []string
}

// testAccCheckProject checks through the API that the project at
// testAccProjectAddress holds want.
func testAccCheckProject(t *testing.T, want testAccProject) resource.TestCheckFunc {
	const address = testAccProjectAddress
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources[address]
		if !ok {
			return fmt.Errorf("%s is not in the state", address)
		}
		api, err := testAccAPIClient(t.Context())
		if err != nil {
			return fmt.Errorf("building the client to check %s: %w", address, err)
		}
		var read struct {
			Name         string  `json:"name"`
			Description  *string `json:"description"`
			UrnNamespace *string `json:"urn_namespace"`
		}
		project := rs.Primary.Attributes["id"]
		err = api.Do(t.Context(), http.MethodGet, api.ProjectsURL(project), nil, &read)
		if err != nil {
			return fmt.Errorf("reading %s: %w", address, err)
		}
		var environments []struct {
			Key string `json:"key"`
		}
		err = api.Do(t.Context(), http.MethodGet, api.ProjectsURL(project, "envs"), nil,
			&environments)
		if err != nil {
			return fmt.Errorf("listing the environments of %s: %w", address, err)
		}
		got := testAccProject{name: read.Name}
		if read.Description != nil {
			got.description = *read.Description
		}
		if read.UrnNamespace != nil {
			got.urnNamespace = *read.UrnNamespace
		}
		for _, environment := range environments {
			got.environments = append(got.environments, environment.Key)
		}
		slices.Sort(got.environments)
		if got.name != want.name || got.description != want.description ||
			got.urnNamespace != want.urnNamespace ||
			!slices.Equal(got.environments, want.environments) {
			return fmt.Errorf("%s holds %+v in Permit, want %+v", address, got, want)
		}
		return nil
	}
}
