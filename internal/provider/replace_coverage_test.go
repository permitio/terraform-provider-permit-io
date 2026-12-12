package provider

import (
	"slices"
	"strings"
	"testing"

	"github.com/permitio/terraform-provider-permit-io/internal/acctest/providerschema"
)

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
		t.Errorf("no replacement test changes %q; add a change of each to replaceOnlyCases "+
			"or immutableAttributesCases", untested)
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
	for _, c := range immutableAttributesCases() {
		for _, change := range c.changes {
			tested = append(tested, c.resourceType+"."+change.attribute)
		}
	}
	return tested
}
