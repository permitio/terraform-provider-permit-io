package provider

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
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

// testAccPolicyRepoAddress is the address of TestAccProjectKeyPolicyRepo's
// repository.
const testAccPolicyRepoAddress = "permitio_policy_repo.test"

// TestAccProjectKeyPolicyRepo checks against the Permit API, with the
// project-level API key in PERMITIO_PROJECT_API_KEY and no environment in the
// provider, that permitio_policy_repo creates a policy repository in the key's
// project with a private key the test generates; that it imports by project and
// key without the private key; that changing the main branch replaces it; and
// that destroy deletes it. The repository's URL is on a host that does not
// resolve, so Permit finds it invalid and never activates it: the test does not
// change the project's active repository.
func TestAccProjectKeyPolicyRepo(t *testing.T) {
	key := acctest.RandomWithPrefix(testAccKeyPrefix)
	const address = testAccPolicyRepoAddress
	config := func(branch string) string {
		return providerConfig + fmt.Sprintf(`
			variable "private_key" {
				type      = string
				sensitive = true
			}

			resource "permitio_policy_repo" "test" {
				key              = %q
				url              = "git@git.invalid:tfacc/%s.git"
				main_branch_name = %q
				credentials = {
					username    = "git"
					private_key = var.private_key
				}
			}`, key, key, branch)
	}
	// variables holds the private key, which PreCheck generates.
	variables := tfconfig.Variables{}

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
			privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
			if err != nil {
				t.Fatalf("generating the private key: %v", err)
			}
			encoded := pem.EncodeToMemory(&pem.Block{
				Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(privateKey),
			})
			variables["private_key"] = tfconfig.StringVariable(string(encoded))
		},
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckKeyLevelDestroy(t),
		Steps: []resource.TestStep{
			{
				Config:          config("main"),
				ConfigVariables: variables,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet(address, "id"),
					resource.TestCheckResourceAttrSet(address, "project"),
					resource.TestCheckResourceAttrSet(address, "status"),
					resource.TestCheckResourceAttr(address, "active", "false"),
					resource.TestCheckResourceAttr(address, "activate_when_validated", "false"),
					testAccCheckPolicyRepo(t, key, "main"),
				),
			},
			{
				ResourceName:      address,
				ConfigVariables:   variables,
				ImportState:       true,
				ImportStateIdFunc: testAccPolicyRepoImportID(address),
				ImportStateVerify: true,
				// Permit may have checked the repository since the apply.
				ImportStateVerifyIgnore: []string{"credentials.private_key", "status"},
			},
			{
				Config:          config("release"),
				ConfigVariables: variables,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address,
							plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				Check: testAccCheckPolicyRepo(t, key, "release"),
			},
		},
	})
}

// testAccPolicyRepoImportID returns the import ID of the repository at address:
// its project and its key.
func testAccPolicyRepoImportID(address string) resource.ImportStateIdFunc {
	return func(s *terraform.State) (string, error) {
		rs, ok := s.RootModule().Resources[address]
		if !ok {
			return "", fmt.Errorf("%s is not in the state", address)
		}
		return rs.Primary.Attributes["project"] + ":" + rs.Primary.Attributes["key"], nil
	}
}

// testAccCheckPolicyRepo checks through the API that the repository at
// testAccPolicyRepoAddress has key and main branch branch in Permit.
func testAccCheckPolicyRepo(t *testing.T, key, branch string) resource.TestCheckFunc {
	const address = testAccPolicyRepoAddress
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
			Key            string `json:"key"`
			MainBranchName string `json:"main_branch_name"`
		}
		attrs := rs.Primary.Attributes
		err = api.Do(t.Context(), http.MethodGet,
			api.ProjectsURL(attrs["project"], "repos", attrs["id"]), nil, &read)
		if err != nil {
			return fmt.Errorf("reading %s: %w", address, err)
		}
		if read.Key != key || read.MainBranchName != branch {
			return fmt.Errorf("%s has key %q and main branch %q in Permit, want %q and %q",
				address, read.Key, read.MainBranchName, key, branch)
		}
		return nil
	}
}
