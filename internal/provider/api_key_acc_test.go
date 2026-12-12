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

// testAccProjectKeyScope points the provider at the project-level API key in
// PERMITIO_PROJECT_API_KEY, with no project or environment in the provider, and
// returns the keys of the key's project and of the environment that
// testAccProjectEnvironment picks: the one in TF_ACC_ENVIRONMENT_ID, or else the
// first one whose key does not start with tf-acc-.
func testAccProjectKeyScope(t *testing.T) (project, environment string) {
	t.Helper()
	apiKey := os.Getenv("PERMITIO_PROJECT_API_KEY")
	if apiKey == "" {
		t.Fatal("PERMITIO_PROJECT_API_KEY must be set to a project-level API key to run " +
			"this acceptance test")
	}
	t.Setenv("PERMITIO_API_KEY", apiKey)
	t.Setenv("PERMITIO_PROJECT", "")
	t.Setenv("PERMITIO_ENVIRONMENT", "")
	environment = testAccProjectEnvironment(t)
	api, err := testAccAPIClient(t.Context())
	if err != nil {
		t.Fatalf("building the client to read the API key's project: %v", err)
	}
	var read struct {
		Key string `json:"key"`
	}
	err = api.Do(t.Context(), http.MethodGet, api.ProjectsURL(api.ProjectID()), nil, &read)
	if err != nil {
		t.Fatalf("reading the API key's project %s: %v", api.ProjectID(), err)
	}
	return read.Key, environment
}

// TestAccProjectKeyAPIKey checks against the Permit API, with the project-level
// admin API key in PERMITIO_PROJECT_API_KEY, that permitio_api_key creates a
// read-only key of the key's project and one of an environment of it, named by
// key, each with a secret; that the API holds them with their scope and access
// level; that each imports by its ID, which sets the keys of its project and
// environment; that a change of the access level replaces a key; and that destroy
// deletes them.
func TestAccProjectKeyAPIKey(t *testing.T) {
	name := acctest.RandomWithPrefix(testAccKeyPrefix)
	const projectAddress = "permitio_api_key.project"
	const environmentAddress = "permitio_api_key.environment"
	config := func(accessLevel string) string {
		return providerConfig + fmt.Sprintf(`
			variable "project" {
				type    = string
				default = ""
			}

			variable "environment" {
				type    = string
				default = ""
			}

			resource "permitio_api_key" "project" {
				name         = "%[1]s-project"
				object_type  = "project"
				project      = var.project
				access_level = %[2]q
			}

			resource "permitio_api_key" "environment" {
				name         = "%[1]s-environment"
				object_type  = "env"
				project      = var.project
				environment  = var.environment
				access_level = "read"
			}`, name, accessLevel)
	}
	variables := tfconfig.Variables{}

	resource.Test(t, resource.TestCase{
		PreCheck: func() {
			project, environment := testAccProjectKeyScope(t)
			variables["project"] = tfconfig.StringVariable(project)
			variables["environment"] = tfconfig.StringVariable(environment)
		},
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKeyLevelDestroy(t),
		Steps: []resource.TestStep{
			{
				Config:          config("read"),
				ConfigVariables: variables,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet(projectAddress, "id"),
					resource.TestCheckResourceAttrSet(projectAddress, "secret"),
					resource.TestCheckResourceAttrSet(projectAddress, "created_at"),
					resource.TestCheckResourceAttrSet(environmentAddress, "secret"),
					testAccCheckAPIKey(t, projectAddress, "project", "read", false),
					testAccCheckAPIKey(t, environmentAddress, "env", "read", true),
				),
			},
			{
				ResourceName:      projectAddress,
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				ResourceName:      environmentAddress,
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				Config:          config("write"),
				ConfigVariables: variables,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(projectAddress,
							plancheck.ResourceActionDestroyBeforeCreate),
						plancheck.ExpectResourceAction(environmentAddress,
							plancheck.ResourceActionNoop),
					},
				},
				Check: testAccCheckAPIKey(t, projectAddress, "project", "write", false),
			},
		},
	})
}

// testAccCheckAPIKey checks through the API that the API key at address has the
// object type and access level, the project of the API key's scope, and an
// environment when withEnvironment is set, and none otherwise.
func testAccCheckAPIKey(t *testing.T, address, objectType, accessLevel string,
	withEnvironment bool,
) resource.TestCheckFunc {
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
			ObjectType    string  `json:"object_type"`
			AccessLevel   string  `json:"access_level"`
			ProjectID     *string `json:"project_id"`
			EnvironmentID *string `json:"environment_id"`
		}
		err = api.Do(t.Context(), http.MethodGet, api.APIKeysURL(rs.Primary.ID), nil, &read)
		if err != nil {
			return fmt.Errorf("reading %s: %w", address, err)
		}
		switch {
		case read.ObjectType != objectType || read.AccessLevel != accessLevel:
			return fmt.Errorf("%s is a %s key with the %s access level in Permit, want a %s "+
				"key with the %s access level", address, read.ObjectType, read.AccessLevel,
				objectType, accessLevel)
		case read.ProjectID == nil || *read.ProjectID != api.ProjectID():
			return fmt.Errorf("%s has the project %v in Permit, want %s", address,
				read.ProjectID, api.ProjectID())
		case withEnvironment != (read.EnvironmentID != nil):
			return fmt.Errorf("%s has the environment %v in Permit, want one: %t", address,
				read.EnvironmentID, withEnvironment)
		}
		return nil
	}
}

// TestAccProjectKeyEnvironmentAPIKey checks against the Permit API, with the
// project-level API key in PERMITIO_PROJECT_API_KEY and no project in the
// provider, that data.permitio_environment_api_key reads the API key of an
// environment of the key's project, in the provider's project and in the project
// it names by key, and that both reads give the same key with a secret.
func TestAccProjectKeyEnvironmentAPIKey(t *testing.T) {
	const inProvider = "data.permitio_environment_api_key.in_provider_project"
	const named = "data.permitio_environment_api_key.named_project"
	variables := tfconfig.Variables{}

	resource.Test(t, resource.TestCase{
		PreCheck: func() {
			project, environment := testAccProjectKeyScope(t)
			variables["project"] = tfconfig.StringVariable(project)
			variables["environment"] = tfconfig.StringVariable(environment)
		},
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: providerConfig + `
					variable "project" {
						type    = string
						default = ""
					}

					variable "environment" {
						type    = string
						default = ""
					}

					data "permitio_environment_api_key" "in_provider_project" {
						environment = var.environment
					}

					data "permitio_environment_api_key" "named_project" {
						project     = var.project
						environment = var.environment
					}`,
				ConfigVariables: variables,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet(inProvider, "id"),
					resource.TestCheckResourceAttrSet(inProvider, "secret"),
					resource.TestCheckResourceAttrPair(inProvider, "id", named, "id"),
					resource.TestCheckResourceAttrPair(inProvider, "secret", named, "secret"),
				),
			},
		},
	})
}
