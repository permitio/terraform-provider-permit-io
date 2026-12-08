package resource_instances_test

import (
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
)

// TestResourceInstanceAttributesNotObject plans resource instances whose
// attributes are valid JSON but not an object, and checks that each plan fails
// with an error that says what attributes must be, before any request reaches
// Permit.
func TestResourceInstanceAttributesNotObject(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Resources, mockpermit.Tenants,
		mockpermit.ResourceInstances)
	values := []struct{ attributes, kind string }{
		{`jsonencode([12])`, "an array"},
		{`jsonencode(null)`, "null"},
		{`jsonencode("12 pages")`, "a string"},
		{`jsonencode(12)`, "a number"},
		{`jsonencode(false)`, "a boolean"},
	}
	steps := make([]resource.TestStep, 0, len(values))
	for _, v := range values {
		detail := `attributes must be a JSON object, such as jsonencode({ pages = 12 }) ` +
			`returns, not ` + v.kind + `. Leave the argument out for an instance without ` +
			`attributes.`
		steps = append(steps, resource.TestStep{
			Config:   instanceAttributesConfig("attributes = " + v.attributes),
			PlanOnly: true,
			ExpectError: regexp.MustCompile(`(?s)Error: Invalid resource instance ` +
				`attributes.*` + strings.Join(strings.Fields(regexp.QuoteMeta(detail)), `\s+`)),
		})
	}

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps:                    steps,
	})

	if requests := m.Requests(http.MethodPost, resourceInstancesPath); len(requests) != 0 {
		t.Errorf("the plans sent %d requests to create an instance, want none",
			len(requests))
	}
}
