package tenant_attributes_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
)

// TestTenantAttributeWithoutDescription runs permitio_tenant_attribute, whose
// description is optional, through the ways a configuration can leave it out. A
// new attribute without one gets an empty description that re-plans clean, so the
// field does not drift between known-after-apply and "". Removing a description
// that was set plans no change and keeps it, also when the type changes in the
// same apply; setting it to "" clears it and re-plans clean.
func TestTenantAttributeWithoutDescription(t *testing.T) {
	m := mockpermit.New(t, mockpermit.TenantAttributes)
	const (
		address     = "permitio_tenant_attribute.region"
		description = "The region the tenant is in"
	)
	attributeID := mockpermit.ObjectID(1)
	attributePath := tenantAttributesPath + "/region"
	withoutDescription := func(attributeType string) string {
		return fmt.Sprintf(`
resource "permitio_tenant_attribute" "region" {
  key  = "region"
  type = %q
}
`, attributeType)
	}
	withDescription := func(attributeType, text string) string {
		return fmt.Sprintf(`
resource "permitio_tenant_attribute" "region" {
  key         = "region"
  type        = %q
  description = %q
}
`, attributeType, text)
	}
	setDescription := `{"type": "string", "description": "The region the tenant is in"}`
	changeType := `{"type": "number", "description": "The region the tenant is in"}`
	clearDescription := `{"type": "number", "description": ""}`

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: withoutDescription("string"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "id", attributeID),
					resource.TestCheckResourceAttr(address, "key", "region"),
					resource.TestCheckResourceAttr(address, "type", "string"),
					resource.TestCheckResourceAttr(address, "description", ""),
					m.CheckRequests(http.MethodPost, tenantAttributesPath, `{
						"key": "region",
						"type": "string",
						"description": ""
					}`),
				),
			},
			{
				Config:   withoutDescription("string"),
				PlanOnly: true,
			},
			{
				Config: withDescription("string", description),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "description", description),
					m.CheckRequests(http.MethodPatch, attributePath, setDescription),
				),
			},
			{
				Config: withoutDescription("string"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address, plancheck.ResourceActionNoop),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "description", description),
					m.CheckRequests(http.MethodPatch, attributePath, setDescription),
				),
			},
			{
				Config: withoutDescription("number"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "type", "number"),
					resource.TestCheckResourceAttr(address, "description", description),
					m.CheckRequests(http.MethodPatch, attributePath, setDescription,
						changeType),
				),
			},
			{
				Config: withDescription("number", ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "description", ""),
					m.CheckRequests(http.MethodPatch, attributePath, setDescription,
						changeType, clearDescription),
				),
			},
			{
				Config:   withDescription("number", ""),
				PlanOnly: true,
			},
		},
	})
}
