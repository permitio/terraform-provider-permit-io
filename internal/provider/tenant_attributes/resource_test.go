package tenant_attributes_test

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

const tenantAttributesPath = "/v2/schema/" + mockpermit.ProjectID + "/" +
	mockpermit.EnvironmentID + "/resources/__tenant/attributes"

// TestTenantAttributeCreateUpdateDestroy runs permitio_tenant_attribute through
// Terraform against the mock Permit API and checks the exact bodies the provider
// sends. The update changes both attributes it can: type and description.
func TestTenantAttributeCreateUpdateDestroy(t *testing.T) {
	m := mockpermit.New(t, mockpermit.TenantAttributes)
	const address = "permitio_tenant_attribute.tier"
	attributeID := mockpermit.ObjectID(1)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: tenantAttributeConfig("string", "The tenant's subscription tier"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "id", attributeID),
					resource.TestCheckResourceAttr(address, "key", "tier"),
					resource.TestCheckResourceAttr(address, "type", "string"),
					resource.TestCheckResourceAttr(address, "description",
						"The tenant's subscription tier"),
					resource.TestCheckResourceAttr(address, "resource_key", "__tenant"),
					resource.TestCheckResourceAttr(address, "resource_id",
						mockpermit.TenantResourceID),
					resource.TestCheckResourceAttr(address, "organization_id",
						mockpermit.OrganizationID),
					resource.TestCheckResourceAttr(address, "project_id", mockpermit.ProjectID),
					resource.TestCheckResourceAttr(address, "environment_id",
						mockpermit.EnvironmentID),
					m.CheckRequests(http.MethodPost, tenantAttributesPath, `{
						"key": "tier",
						"type": "string",
						"description": "The tenant's subscription tier"
					}`),
				),
			},
			{
				Config: tenantAttributeConfig("array", "The tenant's subscription tiers"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "id", attributeID),
					resource.TestCheckResourceAttr(address, "type", "array"),
					resource.TestCheckResourceAttr(address, "description",
						"The tenant's subscription tiers"),
					m.CheckRequests(http.MethodPatch, tenantAttributesPath+"/"+attributeID, `{
						"type": "array",
						"description": "The tenant's subscription tiers"
					}`),
				),
			},
		},
	})

	m.AssertAllRoutesHit()
}

func tenantAttributeConfig(attributeType, description string) string {
	return fmt.Sprintf(`
resource "permitio_tenant_attribute" "tier" {
  key         = "tier"
  type        = %q
  description = %q
}
`, attributeType, description)
}
