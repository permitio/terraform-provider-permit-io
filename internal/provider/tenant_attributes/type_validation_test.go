package tenant_attributes_test

import (
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
)

// TestTenantAttributeInvalidType plans a permitio_tenant_attribute whose type is
// not one Permit has, and checks that the plan fails naming the tenant attribute,
// not a user attribute, before any request reaches Permit.
func TestTenantAttributeInvalidType(t *testing.T) {
	m := mockpermit.New(t, mockpermit.TenantAttributes)
	detail := `Tenant attribute "tier" has type "foo"`
	config := `
resource "permitio_tenant_attribute" "tier" {
  key  = "tier"
  type = "foo"
}
`

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config:   config,
				PlanOnly: true,
				ExpectError: regexp.MustCompile(`(?s)Invalid tenant attribute type.*` +
					strings.Join(strings.Fields(regexp.QuoteMeta(detail)), `\s+`)),
			},
		},
	})

	if requests := m.Requests(http.MethodPost, tenantAttributesPath); len(requests) != 0 {
		t.Errorf("the plan sent %d requests to create an attribute, want none", len(requests))
	}
}
