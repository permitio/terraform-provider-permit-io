package provider

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
	"github.com/permitio/terraform-provider-permit-io/internal/acctest/providerschema"
)

// TestKeyAndScopeChangesForceReplacement changes the key of a role, a tenant and a
// resource instance, and the resource or tenant a role or an instance belongs to,
// one at a time, and checks that Terraform plans to replace the object and that the
// apply against the mock gives it the new value.
func TestKeyAndScopeChangesForceReplacement(t *testing.T) {
	for _, c := range keyAndScopeCases() {
		t.Run(c.resourceType, func(t *testing.T) {
			m := mockpermit.New(t, c.routes...)

			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				CheckDestroy:             m.CheckEmpty,
				Steps: replacementSteps(c.resourceType, c.config, c.base,
					c.changes),
			})
		})
	}
}

func keyAndScopeCases() []immutableAttributesCase {
	return []immutableAttributesCase{
		{
			resourceType: "permitio_role",
			routes: []mockpermit.Routes{
				mockpermit.Resources, mockpermit.Roles, mockpermit.ResourceRoles,
			},
			config: func(v map[string]string) string {
				scope := ""
				if v["resource"] != "" {
					scope = fmt.Sprintf("  resource    = permitio_resource.%s.key\n", v["resource"])
				}
				return documentAndFolderConfig + fmt.Sprintf(`
resource "permitio_role" "this" {
  key         = %q
  name        = "Editor"
  permissions = []
  extends     = []
%s}
`, v["key"], scope)
			},
			base: map[string]string{"key": "editor", "resource": ""},
			// The role starts top-level, becomes a document role, then a folder role.
			changes: []attributeChange{
				{"key", "writer"}, {"resource", "document"}, {"resource", "folder"},
			},
		},
		{
			resourceType: "permitio_tenant",
			routes:       []mockpermit.Routes{mockpermit.Tenants},
			config: func(v map[string]string) string {
				return fmt.Sprintf(`
resource "permitio_tenant" "this" {
  key  = %q
  name = "Acme"
}
`, v["key"])
			},
			base:    map[string]string{"key": "acme"},
			changes: []attributeChange{{"key", "globex"}},
		},
		{
			resourceType: "permitio_resource_instance",
			routes: []mockpermit.Routes{
				mockpermit.Resources, mockpermit.Tenants, mockpermit.ResourceInstances,
			},
			config: func(v map[string]string) string {
				return documentAndFolderConfig + tenantsConfig + fmt.Sprintf(`
resource "permitio_resource_instance" "this" {
  key      = %q
  resource = permitio_resource.%s.key
  tenant   = permitio_tenant.%s.key
}
`, v["key"], v["resource"], v["tenant"])
			},
			base: map[string]string{"key": "handbook", "resource": "document", "tenant": "acme"},
			changes: []attributeChange{
				{"key", "guide"}, {"resource", "folder"}, {"tenant", "globex"},
			},
		},
	}
}

// TestReplaceForcingAttributesHaveATest checks that a replacement test changes each
// attribute whose plan modifiers can force replacement, so that dropping the
// modifier fails a test instead of only changing a line of the schema golden file.
// A replacement that ModifyPlan asks for, such as a resource set's resource, is not
// in the schema, so this test does not see it.
func TestReplaceForcingAttributesHaveATest(t *testing.T) {
	snapshot, err := providerschema.Build(t.Context(), New("test")())
	if err != nil {
		t.Fatal(err)
	}
	forcing := replaceForcingAttributes(snapshot)
	tested := replacementTests()
	var untested []string
	for _, attribute := range forcing {
		if !slices.Contains(tested, attribute) {
			untested = append(untested, attribute)
		}
	}
	if len(forcing) == 0 || len(untested) > 0 {
		t.Errorf("no replacement test changes %q; add a change of each to replaceOnlyCases, "+
			"immutableAttributesCases or keyAndScopeCases", untested)
	}
}

// replaceForcingAttributes returns, as resource_type.path, each attribute and block
// of the snapshot with a plan modifier that can force replacement, by the rule
// providerschema.Diff uses: the modifier's type or description mentions replacing
// or recreating.
func replaceForcingAttributes(snapshot providerschema.Snapshot) []string {
	forces := func(modifiers []string) bool {
		return slices.ContainsFunc(modifiers, func(modifier string) bool {
			lower := strings.ToLower(modifier)
			return strings.Contains(lower, "replace") || strings.Contains(lower, "recreate")
		})
	}
	var forcing []string
	for resourceType, schema := range snapshot.Resources {
		for path, attribute := range schema.Attributes {
			if forces(attribute.PlanModifiers) {
				forcing = append(forcing, resourceType+"."+path)
			}
		}
		for path, block := range schema.Blocks {
			if forces(block.PlanModifiers) {
				forcing = append(forcing, resourceType+"."+path)
			}
		}
	}
	slices.Sort(forcing)
	return forcing
}

// replacementTests returns, as resource_type.attribute, each attribute that a test
// changes and expects Terraform to replace the object for.
func replacementTests() []string {
	var tested []string
	for _, c := range replaceOnlyCases() {
		for _, change := range c.changes {
			tested = append(tested, c.resourceType+"."+change.attribute)
		}
	}
	for _, c := range slices.Concat(immutableAttributesCases(), keyAndScopeCases()) {
		for _, change := range c.changes {
			tested = append(tested, c.resourceType+"."+change.attribute)
		}
	}
	return tested
}
