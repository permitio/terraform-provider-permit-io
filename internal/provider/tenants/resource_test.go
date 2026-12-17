package tenants_test

import (
	"fmt"
	"net/http"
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

const tenantsPath = "/v2/facts/" + mockpermit.ProjectID + "/" + mockpermit.EnvironmentID +
	"/tenants"

// TestTenantCreateUpdateDestroy runs permitio_tenant through Terraform against the
// mock Permit API and checks the exact bodies the provider sends. The update
// changes every attribute the tenant updates in place: name, description and
// attributes. The new attributes keep every key of the old ones, and jsonencode
// writes them the way the provider reads them back.
func TestTenantCreateUpdateDestroy(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Tenants)
	const address = "permitio_tenant.test"

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: tenantConfig("Acme", "First tenant", `{ tier = "gold" }`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "id", mockpermit.ObjectID(1)),
					resource.TestCheckResourceAttr(address, "key", "acme"),
					resource.TestCheckResourceAttr(address, "name", "Acme"),
					resource.TestCheckResourceAttr(address, "description", "First tenant"),
					resource.TestCheckResourceAttr(address, "attributes", `{"tier":"gold"}`),
					resource.TestCheckResourceAttr(address, "organization_id",
						mockpermit.OrganizationID),
					resource.TestCheckResourceAttr(address, "project_id", mockpermit.ProjectID),
					resource.TestCheckResourceAttr(address, "environment_id",
						mockpermit.EnvironmentID),
					resource.TestCheckResourceAttr(address, "created_at",
						"2026-01-01 00:00:00 +0000 UTC"),
					resource.TestCheckResourceAttr(address, "last_action_at",
						"2026-01-01 00:00:00 +0000 UTC"),
					m.CheckRequests(http.MethodPost, tenantsPath, `{
						"key": "acme",
						"name": "Acme",
						"description": "First tenant",
						"attributes": {"tier": "gold"}
					}`),
				),
			},
			{
				Config: tenantConfig("Acme Renamed", "The first tenant, renamed",
					`{ seats = 25, tier = "platinum" }`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "id", mockpermit.ObjectID(1)),
					resource.TestCheckResourceAttr(address, "name", "Acme Renamed"),
					resource.TestCheckResourceAttr(address, "description",
						"The first tenant, renamed"),
					resource.TestCheckResourceAttr(address, "attributes",
						`{"seats":25,"tier":"platinum"}`),
					m.CheckRequests(http.MethodPost, tenantsPath, `{
						"key": "acme",
						"name": "Acme",
						"description": "First tenant",
						"attributes": {"tier": "gold"}
					}`),
					m.CheckRequests(http.MethodPatch, tenantsPath+"/acme", `{
						"name": "Acme Renamed",
						"description": "The first tenant, renamed",
						"attributes": {"seats": 25, "tier": "platinum"}
					}`),
				),
			},
		},
	})

	m.AssertAllRoutesHit()
}

// TestTenantUpdateToEmptyName updates a tenant's name to "". The update must send
// the name, not drop it, so the API replaces the stored name with "" and the read
// gives back "", which matches the plan; a later plan is then empty. Without the
// name on the wire the API would keep the old name and the apply would report an
// inconsistent result.
func TestTenantUpdateToEmptyName(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Tenants)
	const address = "permitio_tenant.test"
	empty := tenantConfig("", "First tenant", `{ tier = "gold" }`)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: tenantConfig("Acme", "First tenant", `{ tier = "gold" }`),
				Check:  resource.TestCheckResourceAttr(address, "name", "Acme"),
			},
			{
				Config: empty,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "name", ""),
					m.CheckRequests(http.MethodPatch, tenantsPath+"/acme", `{
						"name": "",
						"description": "First tenant",
						"attributes": {"tier": "gold"}
					}`),
				),
			},
			{
				Config: empty,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
		},
	})
}

// heredocAttributes are tenant attributes written as a heredoc, with other
// whitespace and key order than the API answers with, and an account number beyond
// 2^53 that a float64 would round to 9007199254740992.
const heredocAttributes = `<<-EOT
    {
      "tier":    "gold",
      "account": 9007199254740993
    }
  EOT`

// heredocAttributesValue is the string heredocAttributes gives.
const heredocAttributesValue = "{\n  \"tier\":    \"gold\",\n  \"account\": 9007199254740993\n}\n"

// TestTenantAttributesJSON checks that the attributes are compared as JSON: a
// heredoc with other whitespace and key order than the API answers with gives an
// empty plan after apply, an integer beyond 2^53 reaches the API and the state
// exact through create, read and update, removing the attributes sends {} and
// leaves them null in the state and empty in the mock, and "{}" stays "{}".
func TestTenantAttributesJSON(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Tenants)
	const address = "permitio_tenant.test"
	const (
		createBody = `{"key": "acme", "name": "Acme", "description": "First tenant",
			"attributes": {"tier": "gold", "account": 9007199254740993}}`
		updateBody = `{"name": "Acme", "description": "First tenant",
			"attributes": {"tier": "platinum", "account": 9007199254740995}}`
		clearBody = `{"name": "Acme", "description": "First tenant", "attributes": {}}`
	)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: attributesConfig("attributes = " + heredocAttributes),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "attributes", heredocAttributesValue),
					m.CheckRequests(http.MethodPost, tenantsPath, createBody),
					m.CheckStoredJSON("tenants/acme", "attributes",
						`{"account":9007199254740993,"tier":"gold"}`),
				),
			},
			{
				Config: attributesConfig(
					`attributes = jsonencode({ account = 9007199254740995, tier = "platinum" })`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "attributes",
						`{"account":9007199254740995,"tier":"platinum"}`),
					m.CheckRequests(http.MethodPatch, tenantsPath+"/acme", updateBody),
					m.CheckStoredJSON("tenants/acme", "attributes",
						`{"account":9007199254740995,"tier":"platinum"}`),
				),
			},
			{
				Config: attributesConfig(""),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckNoResourceAttr(address, "attributes"),
					m.CheckRequests(http.MethodPatch, tenantsPath+"/acme", updateBody,
						clearBody),
					m.CheckStoredJSON("tenants/acme", "attributes", `{}`),
				),
			},
			{
				Config: attributesConfig(`attributes = "{}"`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "attributes", "{}"),
					m.CheckRequests(http.MethodPatch, tenantsPath+"/acme", updateBody,
						clearBody, clearBody),
					m.CheckStoredJSON("tenants/acme", "attributes", `{}`),
				),
			},
		},
	})
}

// attributesConfig returns the acme tenant with the attributes argument, or none.
func attributesConfig(attributes string) string {
	return fmt.Sprintf(`
resource "permitio_tenant" "test" {
  key         = "acme"
  name        = "Acme"
  description = "First tenant"
  %s
}
`, attributes)
}

// TestTenantEmptyDescriptionImports checks that a tenant whose description is the
// empty string keeps it through an import, where no prior description tells an
// answer of "" from none, and that the next plan shows no change.
func TestTenantEmptyDescriptionImports(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Tenants)
	const address = "permitio_tenant.test"
	config := tenantConfig("Acme", "", `{ tier = "gold" }`)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: config,
				Check:  resource.TestCheckResourceAttr(address, "description", ""),
			},
			{
				ResourceName:      address,
				ImportState:       true,
				ImportStateId:     "acme",
				ImportStateVerify: true,
			},
			{
				Config: config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
		},
	})
}

func tenantConfig(name, description, attributes string) string {
	return fmt.Sprintf(`
resource "permitio_tenant" "test" {
  key         = "acme"
  name        = %q
  description = %q
  attributes  = jsonencode(%s)
}
`, name, description, attributes)
}
