package provider

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	permit "github.com/permitio/permit-golang/v2"
)

// TestAccConditionSetRuleForRole checks against the Permit API that a rule with
// is_role grants a top-level role a permission on a resource set, and a rule with
// is_role and is_resource grants it a permission on every instance of a resource;
// that the API lists both by the keys of the sets it generates for the role and
// the resource, "__autogen_" and the key, which the refresh after each apply relies
// on to plan nothing; that both import with the flags in the fourth part of the
// ID; and that destroy deletes them.
func TestAccConditionSetRuleForRole(t *testing.T) {
	testID := acctest.RandomWithPrefix(testAccKeyPrefix)
	documentKey := testID + "-doc"
	roleKey := testID + "-auditor"
	setKey := testID + "-drafts"
	const (
		onSet      = "permitio_condition_set_rule.auditors_read_drafts"
		onResource = "permitio_condition_set_rule.auditors_read_documents"
	)
	config := providerConfig + fmt.Sprintf(`
			resource "permitio_resource" "doc" {
				key  = %q
				name = "Document"
				actions = {
					read  = { name = "Read" }
					write = { name = "Write" }
				}
				attributes = {
					status = { type = "string" }
				}
			}
			resource "permitio_role" "auditor" {
				key  = %q
				name = "Auditor"
			}
			resource "permitio_resource_set" "drafts" {
				key      = %q
				name     = "Drafts"
				resource = permitio_resource.doc.key
				conditions = jsonencode({
					allOf = [{ allOf = [{ "resource.status" = { equals = "draft" } }] }]
				})
			}
			resource "permitio_condition_set_rule" "auditors_read_drafts" {
				user_set     = permitio_role.auditor.key
				is_role      = true
				permission   = "${permitio_resource.doc.key}:read"
				resource_set = permitio_resource_set.drafts.key
			}
			resource "permitio_condition_set_rule" "auditors_read_documents" {
				user_set     = permitio_role.auditor.key
				is_role      = true
				permission   = "${permitio_resource.doc.key}:write"
				resource_set = permitio_resource.doc.key
				is_resource  = true
			}`, documentKey, roleKey, setKey)

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckDestroy,
		Steps: []resource.TestStep{
			{
				Config: config,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(onSet, "user_set", roleKey),
					resource.TestCheckResourceAttr(onSet, "is_role", "true"),
					resource.TestCheckResourceAttr(onSet, "is_resource", "false"),
					resource.TestCheckResourceAttrSet(onSet, "id"),
					resource.TestCheckResourceAttr(onResource, "resource_set", documentKey),
					resource.TestCheckResourceAttr(onResource, "is_role", "true"),
					resource.TestCheckResourceAttr(onResource, "is_resource", "true"),
					testAccCheckRuleListed(t, "__autogen_"+roleKey, "read", setKey),
					testAccCheckRuleListed(t, "__autogen_"+roleKey, "write",
						"__autogen_"+documentKey),
				),
			},
			{
				ResourceName:      onSet,
				ImportState:       true,
				ImportStateId:     roleKey + "," + documentKey + ":read," + setKey + ",is_role",
				ImportStateVerify: true,
			},
			{
				ResourceName: onResource,
				ImportState:  true,
				ImportStateId: roleKey + "," + documentKey + ":write," + documentKey +
					",is_role+is_resource",
				ImportStateVerify: true,
			},
		},
	})
}

// testAccCheckRuleListed checks through the API that it lists a rule of the user
// set, the action and the resource set with these keys.
func testAccCheckRuleListed(t *testing.T, userSet, action, resourceSet string,
) resource.TestCheckFunc {
	return func(*terraform.State) error {
		client, err := testAccPermitClient()
		if err != nil {
			return fmt.Errorf("building the client to list condition set rules: %w", err)
		}
		page, err := client.ConditionSetRules.List(t.Context(), &permit.ConditionSetRulesListOptions{
			UserSet: userSet, Permission: action, ResourceSet: resourceSet,
		})
		if err != nil {
			return fmt.Errorf("listing the rules of %s, %s, %s: %w", userSet, action,
				resourceSet, err)
		}
		rules := page.Data
		if len(rules) != 1 || rules[0].UserSet != userSet || rules[0].ResourceSet != resourceSet {
			return fmt.Errorf("the API lists %+v for %s, %s, %s, want one rule with those "+
				"sets", rules, userSet, action, resourceSet)
		}
		return nil
	}
}
