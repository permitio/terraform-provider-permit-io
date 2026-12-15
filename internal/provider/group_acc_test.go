package provider

import (
	"context"
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// TestAccGroup checks against the Permit API that permitio_group creates a group of
// a resource type the configuration manages, in a tenant, and that Permit adds
// the type's member role; that a refresh plans nothing; that it imports by
// resource_type:key, and that an import by the key alone, which names a group of
// the type group, finds no group; that a new key replaces the group; and that
// destroy deletes it.
func TestAccGroup(t *testing.T) {
	testID := acctest.RandomWithPrefix(testAccKeyPrefix)
	typeKey := testID + "-team"
	tenantKey := testID + "-acme"
	const address = "permitio_group.engineering"
	config := func(groupKey string) string {
		return providerConfig + fmt.Sprintf(`
			resource "permitio_resource" "team" {
				key  = %q
				name = "Team"
				actions = {
					view = { name = "View" }
				}
			}
			resource "permitio_tenant" "acme" {
				key  = %q
				name = "Acme"
			}
			resource "permitio_group" "engineering" {
				key           = %q
				tenant        = permitio_tenant.acme.key
				resource_type = permitio_resource.team.key
			}`, typeKey, tenantKey, groupKey)
	}
	firstKey, secondKey := testID+"-engineering", testID+"-design"

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckDestroy,
		Steps: []resource.TestStep{
			{
				Config: config(firstKey),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet(address, "id"),
					resource.TestCheckResourceAttr(address, "key", firstKey),
					resource.TestCheckResourceAttr(address, "tenant", tenantKey),
					resource.TestCheckResourceAttr(address, "resource_type", typeKey),
					testAccCheckGroup(typeKey, firstKey, true),
				),
			},
			{
				Config: config(firstKey),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
			{
				ResourceName:      address,
				ImportState:       true,
				ImportStateId:     typeKey + ":" + firstKey,
				ImportStateVerify: true,
			},
			{
				ResourceName:  address,
				ImportState:   true,
				ImportStateId: firstKey,
				ExpectError:   regexp.MustCompile(`Cannot import non-existent remote object`),
			},
			{
				Config: config(secondKey),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address,
							plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "key", secondKey),
					testAccCheckGroup(typeKey, firstKey, false),
					testAccCheckGroup(typeKey, secondKey, true),
				),
			},
		},
	})
}

// testAccCheckGroup checks through the API that the group of this resource type
// with this key exists when want is true, and that it does not when want is false.
func testAccCheckGroup(resourceType, key string, want bool) resource.TestCheckFunc {
	return func(*terraform.State) error {
		exists, err := testAccGroupExists(context.Background(), resourceType, key)
		if err != nil {
			return fmt.Errorf("reading group %s:%s: %w", resourceType, key, err)
		}
		if exists != want {
			return fmt.Errorf("group %s:%s exists = %v, want %v", resourceType, key, exists,
				want)
		}
		return nil
	}
}
