package provider

import (
	"context"
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// TestAccGroupMembership checks against the Permit API that permitio_group_member
// makes a user a member of a group, with the group's tenant, and that
// permitio_group_nesting nests one group in another; that the child's users do
// not list the members of the parent, so that the user can also be made a direct
// member of the child; that a refresh plans nothing; that both import by their
// IDs; that a new user replaces the membership; and that destroy removes all.
// Terraform creates the two groups, of the default type group, at once, and
// Permit answers 409 to one of them when the type has no member role yet, which
// the provider sends again.
func TestAccGroupMembership(t *testing.T) {
	testID := acctest.RandomWithPrefix(testAccKeyPrefix)
	tenantKey := testID + "-acme"
	parentKey, childKey := testID+"-engineering", testID+"-platform"
	firstUser, secondUser := testID+"-alice", testID+"-bob"
	const (
		memberAddress  = "permitio_group_member.member"
		nestingAddress = "permitio_group_nesting.engineering_platform"
	)
	const childMember = `
			resource "permitio_group_member" "child" {
				group      = permitio_group.platform.key
				user       = permitio_user.alice.key
				depends_on = [permitio_group_nesting.engineering_platform]
			}`
	config := func(member, extra string) string {
		return providerConfig + extra + fmt.Sprintf(`
			resource "permitio_tenant" "acme" {
				key  = %q
				name = "Acme"
			}
			resource "permitio_group" "engineering" {
				key    = %q
				tenant = permitio_tenant.acme.key
			}
			resource "permitio_group" "platform" {
				key    = %q
				tenant = permitio_tenant.acme.key
			}
			resource "permitio_user" "alice" {
				key = %q
			}
			resource "permitio_user" "bob" {
				key = %q
			}
			resource "permitio_group_member" "member" {
				group = permitio_group.engineering.key
				user  = permitio_user.%s.key
			}
			resource "permitio_group_nesting" "engineering_platform" {
				parent_group = permitio_group.engineering.key
				child_group  = permitio_group.platform.key
			}`, tenantKey, parentKey, childKey, firstUser, secondUser, member)
	}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckDestroy,
		Steps: []resource.TestStep{
			{
				Config: config("alice", ""),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(memberAddress, "id",
						parentKey+":"+firstUser),
					resource.TestCheckResourceAttr(nestingAddress, "id",
						parentKey+":"+childKey),
					testAccCheckGroupList(parentKey, "users", "key", firstUser, true),
					testAccCheckGroupList(parentKey, "children", "group_instance_key",
						childKey, true),
					testAccCheckGroupList(childKey, "users", "key", firstUser, false),
				),
			},
			{
				Config: config("alice", ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
			{
				ResourceName:      memberAddress,
				ImportState:       true,
				ImportStateId:     parentKey + ":" + firstUser,
				ImportStateVerify: true,
			},
			{
				ResourceName:      nestingAddress,
				ImportState:       true,
				ImportStateId:     parentKey + ":" + childKey,
				ImportStateVerify: true,
			},
			{
				Config: config("alice", childMember),
				Check:  testAccCheckGroupList(childKey, "users", "key", firstUser, true),
			},
			{
				Config: config("bob", childMember),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(memberAddress,
							plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccCheckGroupList(parentKey, "users", "key", firstUser, false),
					testAccCheckGroupList(parentKey, "users", "key", secondUser, true),
				),
			},
		},
	})
}

// testAccCheckGroupList checks through the API that list, the users or the
// children of group, has an item whose field is value when want is true, and
// that it has none when want is false.
func testAccCheckGroupList(group, list, field, value string, want bool) resource.TestCheckFunc {
	return func(*terraform.State) error {
		found, err := testAccGroupListHas(context.Background(), group, list, field, value)
		if err != nil {
			return fmt.Errorf("listing the %s of group %s: %w", list, group, err)
		}
		if found != want {
			return fmt.Errorf("group %s lists %s %s = %v, want %v", group, list, value,
				found, want)
		}
		return nil
	}
}
