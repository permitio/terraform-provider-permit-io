package provider

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
)

// tenantDescriptionConfig returns a tenant with the key, and description set to
// the HCL value, or no description when it is empty.
func tenantDescriptionConfig(key, description string) string {
	argument := ""
	if description != "" {
		argument = "description = " + description
	}
	return fmt.Sprintf(`
resource "permitio_tenant" "this" {
  key  = %q
  name = "This"
  %s
}
`, key, argument)
}

// TestTenantDescriptionClearedWithEmptyString checks the way the upgrade guide
// gives to clear a tenant's description: setting it to "" sends "" in the update,
// Permit and the state then hold "", and removing the argument afterwards plans no
// change. When Permit then answers with no description instead of "", the other
// answer the API could give for a cleared description, "" and no argument still
// plan no change.
func TestTenantDescriptionClearedWithEmptyString(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Tenants)
	const (
		address    = "permitio_tenant.this"
		tenantPath = mockFactsPath + "/tenants/this"
		stored     = "tenants/this"
	)
	emptyPlan := []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: tenantDescriptionConfig("this", `"A customer"`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "description", "A customer"),
					m.CheckStoredJSON(stored, "description", `"A customer"`),
				),
			},
			{
				Config: tenantDescriptionConfig("this", `""`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate),
					},
					PostApplyPostRefresh: emptyPlan,
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					m.CheckRequests(http.MethodPatch, tenantPath,
						`{"name": "This", "description": "", "attributes": {}}`),
					resource.TestCheckResourceAttr(address, "description", ""),
					m.CheckStoredJSON(stored, "description", `""`),
				),
			},
			{
				Config: tenantDescriptionConfig("this", ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address, plancheck.ResourceActionNoop),
					},
					PostApplyPostRefresh: emptyPlan,
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					m.CheckRequests(http.MethodPatch, tenantPath,
						`{"name": "This", "description": "", "attributes": {}}`),
					resource.TestCheckResourceAttr(address, "description", ""),
					m.CheckStoredJSON(stored, "description", `""`),
				),
			},
			{
				PreConfig: func() {
					m.SetStored(stored, map[string]any{"description": nil})
				},
				Config: tenantDescriptionConfig("this", `""`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address, plancheck.ResourceActionNoop),
					},
					PostApplyPostRefresh: emptyPlan,
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "description", ""),
					m.CheckStoredJSON(stored, "description", `null`),
				),
			},
			{
				Config: tenantDescriptionConfig("this", ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address, plancheck.ResourceActionNoop),
					},
					PostApplyPostRefresh: emptyPlan,
				},
				Check: m.CheckStoredJSON(stored, "description", `null`),
			},
		},
	})
}

// TestAccTenantDescriptionCleared checks against the Permit API that setting a
// tenant's description to "" clears it in Permit, and that removing the argument
// afterwards plans no change.
func TestAccTenantDescriptionCleared(t *testing.T) {
	key := acctest.RandomWithPrefix(testAccKeyPrefix)
	const address = "permitio_tenant.this"
	emptyPlan := []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckDestroy,
		Steps: []resource.TestStep{
			{
				Config: providerConfig + tenantDescriptionConfig(key, `"A customer"`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "description", "A customer"),
					testAccCheckTenantDescription(key, "A customer"),
				),
			},
			{
				Config: providerConfig + tenantDescriptionConfig(key, `""`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate),
					},
					PostApplyPostRefresh: emptyPlan,
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "description", ""),
					testAccCheckTenantDescription(key, ""),
				),
			},
			{
				Config: providerConfig + tenantDescriptionConfig(key, ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address, plancheck.ResourceActionNoop),
					},
					PostApplyPostRefresh: emptyPlan,
				},
				Check: testAccCheckTenantDescription(key, ""),
			},
		},
	})
}

// testAccCheckTenantDescription reads the tenant with this key through the SDK
// and fails unless Permit holds the description want, where "" also matches a
// tenant with no description.
func testAccCheckTenantDescription(key, want string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		client, err := testAccPermitClient()
		if err != nil {
			return fmt.Errorf("building the client to read tenant %s: %w", key, err)
		}
		tenant, err := client.Api.Tenants.Get(context.Background(), key)
		if err != nil {
			return fmt.Errorf("reading tenant %s: %w", key, err)
		}
		if got := tenant.GetDescription(); got != want {
			return fmt.Errorf("tenant %s has the description %q in Permit, want %q", key,
				got, want)
		}
		return nil
	}
}
