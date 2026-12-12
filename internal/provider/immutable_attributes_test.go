package provider

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
)

// immutableAttributesCase is a resource type with attributes the Permit API cannot
// change in place, while it updates the others: a key names the object in the
// update URL, and a PATCH cannot move a resource set to another resource.
type immutableAttributesCase struct {
	resourceType string
	routes       []mockpermit.Routes
	// config returns the objects the resource under test refers to, and that
	// resource, named "this", with its attributes set from values.
	config func(values map[string]string) string
	// base are the attribute values of the first step.
	base map[string]string
	// changes are the values each later step sets, one immutable attribute at a
	// time.
	changes []attributeChange
}

// TestImmutableAttributesForceReplacement changes each attribute the Permit API
// cannot change in place, one at a time, and checks that Terraform plans to
// replace the object and that the apply against the mock gives it the new value.
func TestImmutableAttributesForceReplacement(t *testing.T) {
	for _, c := range immutableAttributesCases() {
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

func immutableAttributesCases() []immutableAttributesCase {
	return []immutableAttributesCase{
		{
			resourceType: "permitio_resource",
			routes:       []mockpermit.Routes{mockpermit.Resources},
			config: func(v map[string]string) string {
				return fmt.Sprintf(`
resource "permitio_resource" "this" {
  key  = %q
  name = "Document"
  actions = {
    read = { name = "Read" }
  }
}
`, v["key"])
			},
			base:    map[string]string{"key": "document"},
			changes: []attributeChange{{"key", "file"}},
		},
		{
			resourceType: "permitio_user_set",
			routes:       []mockpermit.Routes{mockpermit.ConditionSets},
			config: func(v map[string]string) string {
				return fmt.Sprintf(`
resource "permitio_user_set" "this" {
  key  = %q
  name = "Reviewers"
  conditions = jsonencode({
    allOf = [{ allOf = [{ "subject.team" = { equals = "review" } }] }]
  })
}
`, v["key"])
			},
			base:    map[string]string{"key": "reviewers"},
			changes: []attributeChange{{"key", "editors"}},
		},
		{
			resourceType: "permitio_resource_set",
			routes:       []mockpermit.Routes{mockpermit.Resources, mockpermit.ConditionSets},
			config: func(v map[string]string) string {
				return documentAndFolderConfig + fmt.Sprintf(`
resource "permitio_resource_set" "this" {
  key      = %q
  name     = "Drafts"
  resource = permitio_resource.%s.key
  conditions = jsonencode({
    allOf = [{ allOf = [{ "resource.status" = { equals = "draft" } }] }]
  })
}
`, v["key"], v["resource"])
			},
			base: map[string]string{"key": "drafts", "resource": "document"},
			changes: []attributeChange{
				{"key", "unpublished"}, {"resource", "folder"},
			},
		},
		{
			resourceType: "permitio_proxy_config",
			routes:       []mockpermit.Routes{mockpermit.ProxyConfigs},
			config: func(v map[string]string) string {
				return fmt.Sprintf(`
resource "permitio_proxy_config" "this" {
  key            = %q
  name           = "Billing API"
  auth_mechanism = "Bearer"
  auth_secret = {
    bearer = "example-bearer-token"
  }
  mapping_rules = [
    {
      url         = "https://billing.example.com/v1/invoices"
      http_method = "get"
      resource    = "invoice"
    },
  ]
}
`, v["key"])
			},
			base:    map[string]string{"key": "billing"},
			changes: []attributeChange{{"key", "payments"}},
		},
		{
			resourceType: "permitio_user_attribute",
			routes:       []mockpermit.Routes{mockpermit.ResourceAttributes},
			config: func(v map[string]string) string {
				return fmt.Sprintf(`
resource "permitio_user_attribute" "this" {
  key  = %q
  type = "string"
}
`, v["key"])
			},
			base:    map[string]string{"key": "department"},
			changes: []attributeChange{{"key", "team"}},
		},
		{
			resourceType: "permitio_resource_action_group",
			routes: []mockpermit.Routes{
				mockpermit.Resources, mockpermit.ResourceActionGroups,
			},
			config: func(v map[string]string) string {
				action := map[string]string{"document": "read", "folder": "list"}[v["resource"]]
				return documentAndFolderConfig + fmt.Sprintf(`
resource "permitio_resource_action_group" "this" {
  resource = permitio_resource.%s.key
  key      = %q
  name     = "Editors"
  actions  = [%q]
}
`, v["resource"], v["key"], action)
			},
			base: map[string]string{"key": "editors", "resource": "document"},
			changes: []attributeChange{
				{"key", "writers"}, {"resource", "folder"},
			},
		},
		{
			resourceType: "permitio_user",
			routes:       []mockpermit.Routes{mockpermit.Users},
			config: func(v map[string]string) string {
				return fmt.Sprintf(`
resource "permitio_user" "this" {
  key   = %q
  email = "ci@example.com"
}
`, v["key"])
			},
			base:    map[string]string{"key": "ci-bot"},
			changes: []attributeChange{{"key", "release-bot"}},
		},
	}
}

// documentAndFolderConfig is two resources that resource sets and relations refer
// to.
const documentAndFolderConfig = `
resource "permitio_resource" "document" {
  key  = "document"
  name = "Document"
  actions = {
    read = { name = "Read" }
  }
}

resource "permitio_resource" "folder" {
  key  = "folder"
  name = "Folder"
  actions = {
    list = { name = "List" }
  }
}
`
