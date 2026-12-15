package tenant_attributes_test

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
)

// TestTenantAttributeDataSourceRead reads a tenant attribute the mock Permit API
// serves through the permitio_tenant_attribute data source and checks every
// attribute it exports.
func TestTenantAttributeDataSourceRead(t *testing.T) {
	m := mockpermit.New(t, mockpermit.TenantAttributes)
	const address = "data.permitio_tenant_attribute.region"

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: `
resource "permitio_tenant_attribute" "region" {
  key         = "region"
  type        = "string"
  description = "The region the tenant is in"
}

data "permitio_tenant_attribute" "region" {
  key = permitio_tenant_attribute.region.key
}
`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "id", mockpermit.ObjectID(1)),
					resource.TestCheckResourceAttr(address, "key", "region"),
					resource.TestCheckResourceAttr(address, "type", "string"),
					resource.TestCheckResourceAttr(address, "description",
						"The region the tenant is in"),
					resource.TestCheckResourceAttr(address, "resource_id",
						mockpermit.TenantResourceID),
					resource.TestCheckResourceAttr(address, "resource_key", "__tenant"),
					resource.TestCheckResourceAttr(address, "organization_id",
						mockpermit.OrganizationID),
					resource.TestCheckResourceAttr(address, "project_id", mockpermit.ProjectID),
					resource.TestCheckResourceAttr(address, "environment_id",
						mockpermit.EnvironmentID),
					resource.TestCheckResourceAttr(address, "created_at",
						"2026-01-01 00:00:00 +0000 UTC"),
					resource.TestCheckResourceAttr(address, "updated_at",
						"2026-01-01 00:00:00 +0000 UTC"),
				),
			},
		},
	})
}
