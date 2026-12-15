package provider

import (
	"fmt"
	"net/http"
	"os"
	"testing"

	tfconfig "github.com/hashicorp/terraform-plugin-testing/config"
	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// TestAccProjectKeyEnvironment checks against the Permit API, with the
// project-level API key in PERMITIO_PROJECT_API_KEY and no environment in the
// provider, that permitio_environment creates an environment in the key's project
// with a description; that an update renames it and clears the description it no
// longer sets; that it sets and clears a custom branch name; that it imports by key
// and by project and key; that naming its project by key, not by the ID it has,
// updates it in place; and that destroy deletes it.
func TestAccProjectKeyEnvironment(t *testing.T) {
	key := testAccNewEnvironmentKey()
	const address = testAccEnvironmentAddress
	config := func(arguments string) string {
		return providerConfig + fmt.Sprintf(`
			variable "project" {
				type    = string
				default = ""
			}

			resource "permitio_environment" "test" {
				key = %q
				%s
			}`, key, arguments)
	}
	// variables holds the key of the API key's project, which PreCheck reads.
	variables := tfconfig.Variables{}
	var projectKey string

	resource.Test(t, resource.TestCase{
		PreCheck: func() {
			apiKey := os.Getenv("PERMITIO_PROJECT_API_KEY")
			if apiKey == "" {
				t.Fatal("PERMITIO_PROJECT_API_KEY must be set to a project-level API key " +
					"to run this acceptance test")
			}
			t.Setenv("PERMITIO_API_KEY", apiKey)
			t.Setenv("PERMITIO_PROJECT", "")
			t.Setenv("PERMITIO_ENVIRONMENT", "")
			api, err := testAccAPIClient(t.Context())
			if err != nil {
				t.Fatalf("building the client to read the API key's project: %v", err)
			}
			var project struct {
				Key string `json:"key"`
			}
			err = api.Do(t.Context(), http.MethodGet, api.ProjectsURL(api.ProjectID()), nil,
				&project)
			if err != nil {
				t.Fatalf("reading the API key's project %s: %v", api.ProjectID(), err)
			}
			projectKey = project.Key
			variables["project"] = tfconfig.StringVariable(projectKey)
		},
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKeyLevelDestroy(t),
		Steps: []resource.TestStep{
			{
				Config: config(`
				name        = "Acceptance test"
				description = "Created by TestAccProjectKeyEnvironment"`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet(address, "id"),
					resource.TestCheckResourceAttrPair(address, "project", address,
						"project_id"),
					testAccCheckEnvironment(t, testAccEnvironment{
						name:        "Acceptance test",
						description: "Created by TestAccProjectKeyEnvironment",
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
					testAccCheckEnvironment(t, testAccEnvironment{
						name: "Acceptance test renamed",
					}),
				),
			},
			{
				Config: config(`
				name               = "Acceptance test renamed"
				custom_branch_name = "tf-acc-branch"`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "custom_branch_name",
						"tf-acc-branch"),
					testAccCheckEnvironment(t, testAccEnvironment{
						name:             "Acceptance test renamed",
						customBranchName: "tf-acc-branch",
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
					resource.TestCheckNoResourceAttr(address, "custom_branch_name"),
					testAccCheckEnvironment(t, testAccEnvironment{
						name: "Acceptance test renamed",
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
					return rs.Primary.Attributes["project_id"] + ":" + key, nil
				},
				ImportStateVerify: true,
			},
			{
				// The key of the project the environment has by ID is the same
				// project: the environment is updated in place, not replaced.
				Config: config(`
				project = var.project
				name    = "Acceptance test renamed"`),
				ConfigVariables: variables,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrWith(address, "project",
						func(value string) error {
							if value != projectKey {
								return fmt.Errorf("project is %q, want the key %q", value,
									projectKey)
							}
							return nil
						}),
					testAccCheckEnvironment(t, testAccEnvironment{
						name: "Acceptance test renamed",
					}),
				),
			},
		},
	})
}

// testAccNewEnvironmentKey is the key TestAccProjectKeyEnvironment gives the
// environment it creates in the key's project: TF_ACC_NEW_ENVIRONMENT_KEY when set,
// else a random tfacc- key. CI sets it to a key of its scratch form
// (tf-acc-<run ID>-<run attempt>-test-env) before the test starts, so the job's delete
// step and the daily sweep (scratch-env-sweep.yml) find the environment when a cancel or
// the job's timeout stops the test before its destroy.
func testAccNewEnvironmentKey() string {
	if key := os.Getenv("TF_ACC_NEW_ENVIRONMENT_KEY"); key != "" {
		return key
	}
	return acctest.RandomWithPrefix(testAccKeyPrefix)
}

// testAccEnvironment is what an environment holds in Permit. An empty description
// or custom branch name means none.
type testAccEnvironment struct {
	name, description, customBranchName string
}

// testAccEnvironmentAddress is the address of TestAccProjectKeyEnvironment's
// environment.
const testAccEnvironmentAddress = "permitio_environment.test"

// testAccCheckEnvironment checks through the API that the environment at
// testAccEnvironmentAddress holds want.
func testAccCheckEnvironment(t *testing.T, want testAccEnvironment) resource.TestCheckFunc {
	const address = testAccEnvironmentAddress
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
			Name             string  `json:"name"`
			Description      *string `json:"description"`
			CustomBranchName *string `json:"custom_branch_name"`
		}
		attrs := rs.Primary.Attributes
		err = api.Do(t.Context(), http.MethodGet,
			api.ProjectsURL(attrs["project_id"], "envs", attrs["key"]), nil, &read)
		if err != nil {
			return fmt.Errorf("reading %s: %w", address, err)
		}
		got := testAccEnvironment{name: read.Name}
		if read.Description != nil {
			got.description = *read.Description
		}
		if read.CustomBranchName != nil {
			got.customBranchName = *read.CustomBranchName
		}
		if got != want {
			return fmt.Errorf("%s holds %+v in Permit, want %+v", address, got, want)
		}
		return nil
	}
}
