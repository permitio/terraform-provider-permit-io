package provider

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// TestAccRoleDerivationConditions checks against the Permit API that the
// conditions of a derived role are set on create, changed in place both ways,
// imported by resource:role, and that destroy, which removes the derivation and
// the roles after the conditions, leaves nothing behind.
func TestAccRoleDerivationConditions(t *testing.T) {
	testID := acctest.RandomWithPrefix(testAccKeyPrefix)
	folderKey, fileKey := testID+"-folder", testID+"-file"
	const address = "permitio_role_derivation_conditions.editors"
	config := func(noDirect bool) string {
		return providerConfig + fmt.Sprintf(`
			resource "permitio_resource" "folder" {
				key     = %q
				name    = "Folder"
				actions = {
					list = { name = "List" }
				}
			}
			resource "permitio_resource" "file" {
				key     = %q
				name    = "File"
				actions = {
					read = { name = "Read" }
				}
			}
			resource "permitio_relation" "parent" {
				key              = "parent"
				name             = "Parent"
				subject_resource = permitio_resource.folder.key
				object_resource  = permitio_resource.file.key
			}
			resource "permitio_role" "manager" {
				key         = "manager"
				name        = "Manager"
				resource    = permitio_resource.folder.key
				permissions = ["list"]
			}
			resource "permitio_role" "editor" {
				key         = "editor"
				name        = "Editor"
				resource    = permitio_resource.file.key
				permissions = ["read"]
			}
			resource "permitio_role_derivation" "managers_edit_files" {
				resource    = permitio_resource.file.key
				to_role     = permitio_role.editor.key
				on_resource = permitio_resource.folder.key
				role        = permitio_role.manager.key
				linked_by   = permitio_relation.parent.key
			}
			resource "permitio_role_derivation_conditions" "editors" {
				resource                  = permitio_resource.file.key
				role                      = permitio_role.editor.key
				no_direct_roles_on_object = %t

				depends_on = [permitio_role_derivation.managers_edit_files]
			}`, folderKey, fileKey, noDirect)
	}
	update := resource.ConfigPlanChecks{
		PreApply: []plancheck.PlanCheck{
			plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate),
		},
	}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckDestroy,
		Steps: []resource.TestStep{
			{
				Config: config(true),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "resource", fileKey),
					resource.TestCheckResourceAttr(address, "role", "editor"),
					resource.TestCheckResourceAttr(address, "no_direct_roles_on_object", "true"),
					testAccCheckDerivationConditions(t, fileKey, "editor", true),
				),
			},
			{
				Config:           config(false),
				ConfigPlanChecks: update,
				Check:            testAccCheckDerivationConditions(t, fileKey, "editor", false),
			},
			{
				Config:           config(true),
				ConfigPlanChecks: update,
				Check:            testAccCheckDerivationConditions(t, fileKey, "editor", true),
			},
			{
				ResourceName:                         address,
				ImportState:                          true,
				ImportStateId:                        fileKey + ":editor",
				ImportStateVerify:                    true,
				ImportStateVerifyIdentifierAttribute: "role",
			},
		},
	})
}

// testAccCheckDerivationConditions checks through the API that the derivations
// that grant the role of the resource apply with no_direct_roles_on_object set
// to want.
func testAccCheckDerivationConditions(
	t *testing.T, resourceKey, roleKey string, want bool,
) resource.TestCheckFunc {
	return func(*terraform.State) error {
		client, err := testAccPermitClient()
		if err != nil {
			return fmt.Errorf("building the client to check the conditions of %s:%s: %w",
				resourceKey, roleKey, err)
		}
		role, err := client.ResourceRoles.Get(t.Context(), resourceKey, roleKey)
		if err != nil {
			return fmt.Errorf("getting role %s:%s: %w", resourceKey, roleKey, err)
		}
		if role.GrantedTo == nil {
			return fmt.Errorf("role %s:%s has no derivation in Permit", resourceKey, roleKey)
		}
		got := role.GrantedTo.When != nil && role.GrantedTo.When.NoDirectRolesOnObject
		if got != want {
			return fmt.Errorf("role %s:%s has no_direct_roles_on_object %t in Permit, want %t",
				resourceKey, roleKey, got, want)
		}
		return nil
	}
}
