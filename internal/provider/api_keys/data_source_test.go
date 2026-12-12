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
// the provider's API key, named by key, in the provider's project, which the data
// source leaves out, and checks that the key is read by the environment's ID, the
// key's ID and secret, and that the project stays unset.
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
						"/"+mockpermit.EnvironmentID, 1),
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

// TestEnvironmentAPIKeyOfARecreatedEnvironment reads the key of an environment
// that the data source names by key, replaces the environment with one of the same
// key and reads again. The API resolves an environment named by key in the key's
// read through a cache that a delete does not clear, so the data source reads the
// environment by key first and the key by the environment's ID.
func TestEnvironmentAPIKeyOfARecreatedEnvironment(t *testing.T) {
	m := mockpermit.New(t, mockpermit.APIKeys, mockpermit.Environments)
	m.SetKeyLevel(mockpermit.ProjectLevel)
	config := `
resource "permitio_environment" "dev" {
  key  = "dev"
  name = "Development"
}

data "permitio_environment_api_key" "pdp" {
  environment = permitio_environment.dev.key
}
`

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{Config: config},
			{
				Config: config,
				Taint:  []string{"permitio_environment.dev"},
			},
			{
				Config: config,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(dataSourceAddress, "environment", "dev"),
					resource.TestCheckResourceAttr(dataSourceAddress, "id",
						mockpermit.EnvironmentAPIKeyID(mockpermit.ObjectID(2))),
					resource.TestCheckResourceAttr(dataSourceAddress, "secret",
						mockpermit.EnvironmentAPIKeySecret(mockpermit.ObjectID(2))),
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

// TestEnvironmentAPIKeyReadFails checks that a failed read of the environment,
// which the data source reads first to find its ID, or of its key reports the
// project and environment that the data source names.
func TestEnvironmentAPIKeyReadFails(t *testing.T) {
	for name, failing := range map[string]string{
		"environment": "/v2/projects/" + mockpermit.ProjectID + "/envs/" +
			mockpermit.EnvironmentKey,
		"key": apiKeysPath + "/" + mockpermit.ProjectID + "/" + mockpermit.EnvironmentID,
	} {
		t.Run(name, func(t *testing.T) {
			m := mockpermit.New(t, mockpermit.APIKeys)
			t.Cleanup(m.FailRequests(http.MethodGet, failing, http.StatusInternalServerError, 0))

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
						ExpectError: regexp.MustCompile(
							`Unable to read environment API key(?s:.*)Unable\s+to\s+read\s+` +
								`environment\s+API\s+key\s+"` + mockpermit.ProjectID + `:` +
								mockpermit.EnvironmentKey + `":\s+500\s+Internal\s+Server\s+Error`),
					},
				},
			})
		})
	}
}
