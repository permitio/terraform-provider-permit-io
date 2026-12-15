package resources_test

import (
	"fmt"
	"net/http"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
)

// actionAttributesConfig returns the resource "document" with the actions read and
// write, where read has readAttributes, an HCL line that may be empty, and name.
func actionAttributesConfig(name, readAttributes string) string {
	return fmt.Sprintf(`
resource "permitio_resource" "document" {
  key  = "document"
  name = %q
  actions = {
    read = {
      name = "Read"
      %s
    }
    write = { name = "Write" }
  }
}
`, name, readAttributes)
}

// TestResourceActionAttributes runs the attributes of an action through Terraform
// against the mock Permit API: the create sends them with their numbers as
// written, a change sends the new object, the import reads them back, removing the
// argument plans nothing and keeps them, an update of the resource sends them as
// they are and leaves out those of an action without attributes, and
// jsonencode({}) sends null, which clears them.
func TestResourceActionAttributes(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Resources)
	const address = "permitio_resource.document"
	path := resourcesPath + "/document"
	readAttributes := tfjsonpath.New("actions").AtMapKey("read").AtMapKey("attributes")
	writeAttributes := tfjsonpath.New("actions").AtMapKey("write").AtMapKey("attributes")

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: actionAttributesConfig("Document",
					`attributes = jsonencode({ risk = "low", limit = 9007199254740993 })`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "actions.read.attributes",
						`{"limit":9007199254740993,"risk":"low"}`),
					m.CheckRequests(http.MethodPost, resourcesPath,
						`{"key": "document", "name": "Document", "attributes": null,
						  "actions": {
						    "read": {"name": "Read",
						             "attributes": {"risk": "low", "limit": 9007199254740993}},
						    "write": {"name": "Write"}}}`),
				),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(address, writeAttributes, knownvalue.Null()),
				},
			},
			{
				Config: actionAttributesConfig("Document",
					`attributes = jsonencode({ risk = "high" })`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "actions.read.attributes",
						`{"risk":"high"}`),
					m.CheckRequests(http.MethodPatch, path,
						`{"name": "Document", "attributes": null, "actions": {
						    "read": {"name": "Read", "attributes": {"risk": "high"}},
						    "write": {"name": "Write"}}}`),
				),
			},
			{
				ResourceName:      address,
				ImportState:       true,
				ImportStateId:     "document",
				ImportStateVerify: true,
			},
			{
				Config: actionAttributesConfig("Document", ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(address, readAttributes,
						knownvalue.StringExact(`{"risk":"high"}`)),
				},
			},
			{
				Config: actionAttributesConfig("Documents", ""),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(address, readAttributes,
						knownvalue.StringExact(`{"risk":"high"}`)),
					statecheck.ExpectKnownValue(address, writeAttributes, knownvalue.Null()),
				},
				Check: m.CheckRequests(http.MethodPatch, path,
					`{"name": "Document", "attributes": null, "actions": {
					    "read": {"name": "Read", "attributes": {"risk": "high"}},
					    "write": {"name": "Write"}}}`,
					`{"name": "Documents", "attributes": null, "actions": {
					    "read": {"name": "Read", "attributes": {"risk": "high"}},
					    "write": {"name": "Write"}}}`),
			},
			{
				Config: actionAttributesConfig("Documents", `attributes = jsonencode({})`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(address, readAttributes,
						knownvalue.StringExact(`{}`)),
				},
				Check: m.CheckRequests(http.MethodPatch, path,
					`{"name": "Document", "attributes": null, "actions": {
					    "read": {"name": "Read", "attributes": {"risk": "high"}},
					    "write": {"name": "Write"}}}`,
					`{"name": "Documents", "attributes": null, "actions": {
					    "read": {"name": "Read", "attributes": {"risk": "high"}},
					    "write": {"name": "Write"}}}`,
					`{"name": "Documents", "attributes": null, "actions": {
					    "read": {"name": "Read", "attributes": null},
					    "write": {"name": "Write"}}}`),
			},
		},
	})
}

// TestResourceActionAttributesAddedAction checks that an action added with
// attributes sends them in the update that adds it.
func TestResourceActionAttributesAddedAction(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Resources)
	const address = "permitio_resource.document"

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{Config: actionAttributesConfig("Document", "")},
			{
				Config: `
resource "permitio_resource" "document" {
  key  = "document"
  name = "Document"
  actions = {
    read   = { name = "Read" }
    write  = { name = "Write" }
    delete = { name = "Delete", attributes = jsonencode({ risk = "high" }) }
  }
}
`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "actions.delete.attributes",
						`{"risk":"high"}`),
					m.CheckRequests(http.MethodPatch, resourcesPath+"/document",
						`{"name": "Document", "attributes": null, "actions": {
						    "read": {"name": "Read"},
						    "write": {"name": "Write"},
						    "delete": {"name": "Delete", "attributes": {"risk": "high"}}}}`),
				),
			},
		},
	})
}

// TestResourceActionAttributesDataSource reads the attributes of a resource's
// actions through the permitio_resource data source: the object for an action
// that has some, and null for one that has none.
func TestResourceActionAttributesDataSource(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Resources)
	const address = "data.permitio_resource.document"

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: actionAttributesConfig("Document",
					`attributes = jsonencode({ risk = "low", scopes = ["a", "b"] })`) + `
data "permitio_resource" "document" {
  key = permitio_resource.document.key
}
`,
				Check: resource.TestCheckResourceAttr(address, "actions.read.attributes",
					`{"risk":"low","scopes":["a","b"]}`),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(address, tfjsonpath.New("actions").
						AtMapKey("write").AtMapKey("attributes"), knownvalue.Null()),
				},
			},
		},
	})
}

// TestResourceActionAttributesNotAnObject checks that action attributes that are
// valid JSON but not an object fail the plan, before any request.
func TestResourceActionAttributesNotAnObject(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Resources)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: actionAttributesConfig("Document", `attributes = jsonencode("high")`),
				ExpectError: regexp.MustCompile(
					`attributes must be a JSON object(.|\n)*not\s+a\s+string`),
			},
		},
	})
	if requests := m.Requests(http.MethodPost, resourcesPath); len(requests) != 0 {
		t.Errorf("the failed plan sent %d resource creates", len(requests))
	}
}
