package provider

import (
	"fmt"
	"reflect"
	"slices"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// TestAccResourceActionGroup checks against the Permit API that an action group is
// created with its actions, description and attributes; that an update changes its
// name and actions and clears the description and attributes it no longer sets;
// that each apply leaves nothing to plan; that it imports by resource:key; and that
// destroy deletes it.
func TestAccResourceActionGroup(t *testing.T) {
	testID := acctest.RandomWithPrefix(testAccKeyPrefix)
	documentKey := testID + "-doc"
	groupKey := testID + "-editors"
	const address = "permitio_resource_action_group.editors"
	config := func(arguments string) string {
		return providerConfig + fmt.Sprintf(`
			resource "permitio_resource" "doc" {
				key  = %q
				name = "Document"
				actions = {
					read  = { name = "Read" }
					write = { name = "Write" }
					share = { name = "Share" }
				}
			}
			resource "permitio_resource_action_group" "editors" {
				resource = permitio_resource.doc.key
				key      = %q
				%s
			}`, documentKey, groupKey, arguments)
	}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckDestroy,
		Steps: []resource.TestStep{
			{
				Config: config(`
					name        = "Editors"
					description = "Read and change documents"
					actions     = ["read", "write"]
					attributes  = jsonencode({ tier = "gold" })`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet(address, "id"),
					resource.TestCheckResourceAttrPair(address, "resource_id",
						"permitio_resource.doc", "id"),
					resource.TestCheckResourceAttr(address, "attributes", `{"tier":"gold"}`),
					testAccCheckActionGroup(t, documentKey, groupKey, testAccActionGroup{
						name: "Editors", description: "Read and change documents",
						actions:    []string{"read", "write"},
						attributes: map[string]any{"tier": "gold"},
					}),
				),
			},
			{
				Config: config(`
					name    = "Writers"
					actions = ["share"]`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckNoResourceAttr(address, "description"),
					resource.TestCheckNoResourceAttr(address, "attributes"),
					testAccCheckActionGroup(t, documentKey, groupKey, testAccActionGroup{
						name: "Writers", actions: []string{"share"},
					}),
				),
			},
			{
				ResourceName:      address,
				ImportState:       true,
				ImportStateId:     documentKey + ":" + groupKey,
				ImportStateVerify: true,
			},
		},
	})
}

// testAccActionGroup is what an action group holds in Permit. An empty description
// or nil attributes mean none.
type testAccActionGroup struct {
	name, description string
	actions           []string
	attributes        map[string]any
}

// testAccCheckActionGroup checks through the API that the action group of the
// resource holds want.
func testAccCheckActionGroup(
	t *testing.T, resourceKey, key string, want testAccActionGroup,
) resource.TestCheckFunc {
	return func(*terraform.State) error {
		client, err := testAccPermitClient()
		if err != nil {
			return fmt.Errorf("building the client to check action group %s:%s: %w",
				resourceKey, key, err)
		}
		group, err := client.ResourceActionGroups.Get(t.Context(), resourceKey, key)
		if err != nil {
			return fmt.Errorf("getting action group %s:%s: %w", resourceKey, key, err)
		}
		got := testAccActionGroup{
			name: group.Name, description: group.Description,
			actions:    slices.Sorted(slices.Values(group.Actions)),
			attributes: map[string]any(group.Attributes),
		}
		if len(got.attributes) == 0 {
			got.attributes = nil
		}
		want.actions = slices.Sorted(slices.Values(want.actions))
		if !reflect.DeepEqual(got, want) {
			return fmt.Errorf("action group %s:%s holds %+v in Permit, want %+v",
				resourceKey, key, got, want)
		}
		return nil
	}
}
