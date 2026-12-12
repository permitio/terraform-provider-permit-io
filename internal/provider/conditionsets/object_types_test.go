package conditionsets_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
)

// profileDocumentsConfig is a resource with attributes of type object and
// object_array, and a resource set on it whose conditions check the object.
const profileDocumentsConfig = `
resource "permitio_resource" "document" {
  key     = "document"
  name    = "Document"
  actions = {
    read = { name = "Read" }
  }
  attributes = {
    profile = { type = "object" }
    history = { type = "object_array" }
  }
}

resource "permitio_resource_set" "by_staff" {
  key      = "by_staff"
  name     = "By staff"
  resource = permitio_resource.document.key
  conditions = jsonencode({
    allOf = [{ allOf = [{ "resource.profile.staff" = { equals = true } }] }]
  })
}

data "permitio_condition_set" "by_staff" {
  key = permitio_resource_set.by_staff.key
}
`

// TestResourceSetOnResourceWithObjectAttributes creates, imports, refreshes and
// updates a resource set whose resource has attributes of type object and
// object_array, which the API returns in the set, and reads it through the data
// source.
func TestResourceSetOnResourceWithObjectAttributes(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Resources, mockpermit.ConditionSets)
	const (
		address = "permitio_resource_set.by_staff"
		data    = "data.permitio_condition_set.by_staff"
	)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: profileDocumentsConfig,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "resource", "document"),
					resource.TestCheckResourceAttr(data, "resource", "document"),
					resource.TestCheckResourceAttr(data, "type", "resourceset"),
					resource.TestCheckResourceAttrPair(data, "id", address, "id"),
				),
			},
			{
				ResourceName:      address,
				ImportState:       true,
				ImportStateId:     "by_staff",
				ImportStateVerify: true,
			},
			{
				Config: strings.Replace(profileDocumentsConfig, `name     = "By staff"`,
					`name     = "Written by staff"`, 1),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "name", "Written by staff"),
					m.CheckRequests(http.MethodPatch, conditionSetsPath+"/by_staff", `{
						"name": "Written by staff",
						"description": "",
						"conditions": {"allOf": [{"allOf": [
							{"resource.profile.staff": {"equals": true}}]}]}
					}`),
				),
			},
		},
	})
}
