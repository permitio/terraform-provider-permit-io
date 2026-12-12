package provider

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// TestAccUser checks against the Permit API that a user is created with its email,
// whose local part keeps its case, names and attributes, together with a role
// assignment of the user in the same apply; that an update changes its first name
// and clears the email, last name and attributes it no longer sets; that each apply
// leaves nothing to plan; that it imports by key; and that destroy deletes the user
// and the assignment.
func TestAccUser(t *testing.T) {
	testID := acctest.RandomWithPrefix(testAccKeyPrefix)
	userKey := testID + "-ci@example.com"
	roleKey := testID + "-deployer"
	tenantKey := testID + "-acme"
	const address = "permitio_user.ci"
	config := func(arguments string) string {
		return providerConfig + fmt.Sprintf(`
			resource "permitio_user" "ci" {
				key = %q
				%s
			}
			resource "permitio_role" "deployer" {
				key         = %q
				name        = "Deployer"
				permissions = []
			}
			resource "permitio_tenant" "acme" {
				key  = %q
				name = "Acme"
			}
			resource "permitio_role_assignment" "ci_deployer" {
				user   = permitio_user.ci.key
				role   = permitio_role.deployer.key
				tenant = permitio_tenant.acme.key
			}`, userKey, arguments, roleKey, tenantKey)
	}
	assignment := testAccAssignmentKeys{user: userKey, role: roleKey, tenant: tenantKey}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckDestroy,
		Steps: []resource.TestStep{
			{
				Config: config(`
					email      = "CI.Bot@example.com"
					first_name = "CI"
					last_name  = "Bot"
					attributes = jsonencode({ team = "platform" })`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet(address, "id"),
					resource.TestCheckResourceAttr(address, "attributes",
						`{"team":"platform"}`),
					testAccCheckUser(t, userKey, testAccUser{
						email: "CI.Bot@example.com", firstName: "CI", lastName: "Bot",
						attributes: map[string]any{"team": "platform"},
					}),
					testAccCheckAssignment(assignment, true),
				),
			},
			{
				Config: config(`
					first_name = "Release"`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckNoResourceAttr(address, "email"),
					resource.TestCheckNoResourceAttr(address, "last_name"),
					resource.TestCheckNoResourceAttr(address, "attributes"),
					testAccCheckUser(t, userKey, testAccUser{firstName: "Release"}),
					testAccCheckAssignment(assignment, true),
				),
			},
			{
				ResourceName:      address,
				ImportState:       true,
				ImportStateId:     userKey,
				ImportStateVerify: true,
			},
		},
	})
}

// testAccUser is what a user holds in Permit. An empty string or nil attributes
// mean none.
type testAccUser struct {
	email, firstName, lastName string
	attributes                 map[string]any
}

// testAccCheckUser checks through the API that the user with key key holds want.
func testAccCheckUser(t *testing.T, key string, want testAccUser) resource.TestCheckFunc {
	return func(*terraform.State) error {
		client, err := testAccPermitClient()
		if err != nil {
			return fmt.Errorf("building the client to check user %s: %w", key, err)
		}
		user, err := client.Api.Users.Get(t.Context(), key)
		if err != nil {
			return fmt.Errorf("getting user %s: %w", key, err)
		}
		got := testAccUser{
			email: user.GetEmail(), firstName: user.GetFirstName(),
			lastName: user.GetLastName(), attributes: user.Attributes,
		}
		if len(got.attributes) == 0 {
			got.attributes = nil
		}
		if !reflect.DeepEqual(got, want) {
			return fmt.Errorf("user %s holds %+v in Permit, want %+v", key, got, want)
		}
		return nil
	}
}
