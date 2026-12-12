package api_keys_test

import (
	"net/http"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
)

const dataSourceAddress = "data.permitio_environment_api_key.pdp"

// TestEnvironmentAPIKeyInTheProviderProject reads the key of the environment of
// the provider's API key, by key, in the provider's project, which the data source
// leaves out, and checks the read's path, the key's ID and secret, and that the
// project stays unset.
func TestEnvironmentAPIKeyInTheProviderProject(t *testing.T) {
	m := mockpermit.New(t, mockpermit.APIKeys)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: `
data "permitio_environment_api_key" "pdp" {
  environment = "` + mockpermit.EnvironmentKey + `"
}
`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(dataSourceAddress, "id",
						mockpermit.EnvironmentAPIKeyID(mockpermit.EnvironmentID)),
					resource.TestCheckResourceAttr(dataSourceAddress, "secret",
						mockpermit.EnvironmentAPIKeySecret(mockpermit.EnvironmentID)),
					resource.TestCheckNoResourceAttr(dataSourceAddress, "project"),
					checkReads(m, apiKeysPath+"/"+mockpermit.ProjectID+
						"/"+mockpermit.EnvironmentKey, 1),
				),
			},
		},
	})
}

// TestEnvironmentAPIKeyOfAnotherProject reads, with an organization-level provider
// key and no project in the provider, the key of an environment that the same
// apply creates in another project, which the data source names by key.
func TestEnvironmentAPIKeyOfAnotherProject(t *testing.T) {
	m := mockpermit.New(t, mockpermit.APIKeys, mockpermit.Environments)
	m.SetKeyLevel(mockpermit.OrganizationLevel)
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

data "permitio_environment_api_key" "pdp" {
  project     = permitio_environment.dev.project
  environment = permitio_environment.dev.key
}
`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(dataSourceAddress, "project",
						mockpermit.OtherProjectKey),
					resource.TestCheckResourceAttr(dataSourceAddress, "environment", "dev"),
					resource.TestCheckResourceAttr(dataSourceAddress, "id",
						mockpermit.EnvironmentAPIKeyID(environmentID)),
					resource.TestCheckResourceAttr(dataSourceAddress, "secret",
						mockpermit.EnvironmentAPIKeySecret(environmentID)),
				),
			},
		},
	})
}

// TestEnvironmentAPIKeyNeedsAProject checks that, with an organization-level
// provider key and no project in the provider, a data source without a project
// fails before any read, with an error that says where to set one.
func TestEnvironmentAPIKeyNeedsAProject(t *testing.T) {
	m := mockpermit.New(t, mockpermit.APIKeys)
	m.SetKeyLevel(mockpermit.OrganizationLevel)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: `
data "permitio_environment_api_key" "pdp" {
  environment = "` + mockpermit.EnvironmentKey + `"
}
`,
				ExpectError: regexp.MustCompile(`Missing Permit.io project(?s:.*)Set\s+project\s+` +
					`in\s+the\s+data\s+source\s+or\s+in\s+the\s+provider`),
			},
		},
	})
	for _, request := range m.RequestsUnder(http.MethodGet, apiKeysPath+"/") {
		if request.Path != apiKeysPath+"/scope" {
			t.Errorf("sent GET %s, want only the read of the API key scope", request.Path)
		}
	}
}

// TestEnvironmentAPIKeyReadFails checks that a read of an environment's key that
// fails reports the project and environment it read.
func TestEnvironmentAPIKeyReadFails(t *testing.T) {
	m := mockpermit.New(t, mockpermit.APIKeys)
	t.Cleanup(m.FailRequests(http.MethodGet,
		apiKeysPath+"/"+mockpermit.ProjectID+"/"+mockpermit.EnvironmentKey,
		http.StatusInternalServerError, 0))

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: `
data "permitio_environment_api_key" "pdp" {
  environment = "` + mockpermit.EnvironmentKey + `"
}
`,
				ExpectError: regexp.MustCompile(`Unable to read environment API key(?s:.*)` +
					`Unable\s+to\s+read\s+environment\s+API\s+key\s+"` + mockpermit.ProjectID +
					`:` + mockpermit.EnvironmentKey + `":\s+500\s+Internal\s+Server\s+Error`),
			},
		},
	})
}
