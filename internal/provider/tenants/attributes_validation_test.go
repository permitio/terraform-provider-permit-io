package tenants_test

import (
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
)

// TestTenantAttributesNotObject plans tenants whose attributes are valid JSON but
// not an object, and checks that each plan fails with an error that says what
// attributes must be, before any request reaches Permit.
func TestTenantAttributesNotObject(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Tenants)
	values := []struct{ attributes, kind string }{
		{`jsonencode(["gold"])`, "an array"},
		{`jsonencode(null)`, "null"},
		{`jsonencode("gold")`, "a string"},
		{`jsonencode(12)`, "a number"},
		{`jsonencode(true)`, "a boolean"},
	}
	steps := make([]resource.TestStep, 0, len(values))
	for _, v := range values {
		detail := `attributes must be a JSON object, such as jsonencode({ tier = "gold" }) ` +
			`returns, not ` + v.kind + `. Leave the argument out for a tenant without ` +
			`attributes.`
		steps = append(steps, resource.TestStep{
			Config:   attributesConfig("attributes  = " + v.attributes),
			PlanOnly: true,
			ExpectError: regexp.MustCompile(`(?s)Error: Invalid tenant attributes.*` +
				strings.Join(strings.Fields(regexp.QuoteMeta(detail)), `\s+`)),
		})
	}

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps:                    steps,
	})

	if requests := m.Requests(http.MethodPost, tenantsPath); len(requests) != 0 {
		t.Errorf("the plans sent %d requests to create a tenant, want none", len(requests))
	}
}
