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

// typeAttributesConfig returns the resource "document" with the action read, name
// and typeAttributes, an HCL line that may be empty.
func typeAttributesConfig(name, typeAttributes string) string {
	return fmt.Sprintf(`
resource "permitio_resource" "document" {
  key  = "document"
  name = %q
  actions = {
    read = { name = "Read" }
  }
  %s
}
`, name, typeAttributes)
}

// TestResourceTypeAttributes runs the type attributes of a resource through
// Terraform against the mock Permit API: the create sends them with their numbers
// as written, a change sends the new object, the import reads them back, removing
// the argument plans nothing and keeps them, an update of the resource's name sends
// them as they are, and jsonencode({}) sends null, which clears them.
func TestResourceTypeAttributes(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Resources)
	const address = "permitio_resource.document"
	path := resourcesPath + "/document"
	typeAttributes := tfjsonpath.New("type_attributes")
	const (
		changed = `{"name": "Document", "attributes": null,
			"actions": {"read": {"name": "Read"}},
			"type_attributes": {"tier": "silver", "owner": {"team": "docs", "ids": [1, 2]}}}`
		renamed = `{"name": "Documents", "attributes": null,
			"actions": {"read": {"name": "Read"}},
			"type_attributes": {"tier": "silver", "owner": {"team": "docs", "ids": [1, 2]}}}`
		cleared = `{"name": "Documents", "attributes": null,
			"actions": {"read": {"name": "Read"}}, "type_attributes": null}`
		changedState = `{"owner":{"ids":[1,2],"team":"docs"},"tier":"silver"}`
	)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: typeAttributesConfig("Document",
					`type_attributes = jsonencode({ tier = "gold", quota = 9007199254740993 })`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "type_attributes",
						`{"quota":9007199254740993,"tier":"gold"}`),
					m.CheckRequests(http.MethodPost, resourcesPath,
						`{"key": "document", "name": "Document", "attributes": null,
						  "actions": {"read": {"name": "Read"}},
						  "type_attributes": {"tier": "gold", "quota": 9007199254740993}}`),
				),
			},
			{
				Config: typeAttributesConfig("Document", `type_attributes = jsonencode({
    tier  = "silver"
    owner = { team = "docs", ids = [1, 2] }
  })`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "type_attributes", changedState),
					m.CheckRequests(http.MethodPatch, path, changed),
				),
			},
			{
				ResourceName:      address,
				ImportState:       true,
				ImportStateId:     "document",
				ImportStateVerify: true,
			},
			{
				Config: typeAttributesConfig("Document", ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(address, typeAttributes,
						knownvalue.StringExact(changedState)),
				},
			},
			{
				Config: typeAttributesConfig("Documents", ""),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(address, typeAttributes,
						knownvalue.StringExact(changedState)),
				},
				Check: m.CheckRequests(http.MethodPatch, path, changed, renamed),
			},
			{
				Config: typeAttributesConfig("Documents", `type_attributes = jsonencode({})`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(address, typeAttributes,
						knownvalue.StringExact(`{}`)),
				},
				Check: m.CheckRequests(http.MethodPatch, path, changed, renamed, cleared),
			},
		},
	})
}

// TestResourceTypeAttributesEmptyObject checks that type attributes set to an empty
// object are left out of the create and stay an empty object in the state, and that
// removing the argument then plans nothing.
func TestResourceTypeAttributesEmptyObject(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Resources)
	const address = "permitio_resource.document"

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: typeAttributesConfig("Document", `type_attributes = jsonencode({})`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "type_attributes", `{}`),
					m.CheckRequests(http.MethodPost, resourcesPath,
						`{"key": "document", "name": "Document", "attributes": null,
						  "actions": {"read": {"name": "Read"}}}`),
				),
			},
			{
				Config: typeAttributesConfig("Document", ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(address, tfjsonpath.New("type_attributes"),
						knownvalue.StringExact(`{}`)),
				},
			},
		},
	})
}

// TestResourceTypeAttributesLeftOut checks that a resource created without type
// attributes has null ones in the state and leaves them out of the create and of an
// update, and that adding the argument later sends them.
func TestResourceTypeAttributesLeftOut(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Resources)
	const address = "permitio_resource.document"
	nullTypeAttributes := []statecheck.StateCheck{
		statecheck.ExpectKnownValue(address, tfjsonpath.New("type_attributes"),
			knownvalue.Null()),
	}
	const renamed = `{"name": "Documents", "attributes": null,
		"actions": {"read": {"name": "Read"}}}`

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config:            typeAttributesConfig("Document", ""),
				ConfigStateChecks: nullTypeAttributes,
				Check: m.CheckRequests(http.MethodPost, resourcesPath,
					`{"key": "document", "name": "Document", "attributes": null,
					  "actions": {"read": {"name": "Read"}}}`),
			},
			{
				Config:            typeAttributesConfig("Documents", ""),
				ConfigStateChecks: nullTypeAttributes,
				Check:             m.CheckRequests(http.MethodPatch, resourcesPath+"/document", renamed),
			},
			{
				Config: typeAttributesConfig("Documents",
					`type_attributes = jsonencode({ tier = "gold" })`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "type_attributes", `{"tier":"gold"}`),
					m.CheckRequests(http.MethodPatch, resourcesPath+"/document", renamed,
						`{"name": "Documents", "attributes": null,
						  "actions": {"read": {"name": "Read"}},
						  "type_attributes": {"tier": "gold"}}`),
				),
			},
		},
	})
}

// TestResourceTypeAttributesUnknown sets the type attributes from a value that is
// only known once another resource is created, and checks that the plan accepts it
// and the create sends the value.
func TestResourceTypeAttributesUnknown(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Resources)
	config := typeAttributesConfig("Document",
		`type_attributes = jsonencode({ folder_id = permitio_resource.folder.id })`) + `
resource "permitio_resource" "folder" {
  key     = "folder"
  name    = "Folder"
  actions = { read = { name = "Read" } }
}
`

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectUnknownValue("permitio_resource.document",
							tfjsonpath.New("type_attributes")),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.TestCheckResourceAttr("permitio_resource.document",
					"type_attributes", `{"folder_id":"`+mockpermit.ObjectID(1)+`"}`),
			},
		},
	})
}

// TestResourceTypeAttributesDataSource reads the type attributes of a resource
// through the permitio_resource data source, and null for a resource that has none.
func TestResourceTypeAttributesDataSource(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Resources)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: typeAttributesConfig("Document",
					`type_attributes = jsonencode({ tier = "gold", regions = ["eu", "us"] })`) + `
resource "permitio_resource" "plain" {
  key     = "plain"
  name    = "Plain"
  actions = { read = { name = "Read" } }
}

data "permitio_resource" "document" {
  key = permitio_resource.document.key
}

data "permitio_resource" "plain" {
  key = permitio_resource.plain.key
}
`,
				Check: resource.TestCheckResourceAttr("data.permitio_resource.document",
					"type_attributes", `{"regions":["eu","us"],"tier":"gold"}`),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("data.permitio_resource.plain",
						tfjsonpath.New("type_attributes"), knownvalue.Null()),
				},
			},
		},
	})
}

// TestResourceTypeAttributesNotAnObject checks that type attributes that are valid
// JSON but not an object fail the plan, before any request.
func TestResourceTypeAttributesNotAnObject(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Resources)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: typeAttributesConfig("Document", `type_attributes = jsonencode(["gold"])`),
				ExpectError: regexp.MustCompile(
					`type_attributes must be a JSON object(.|\n)*not\s+an\s+array`),
			},
		},
	})
	if requests := m.Requests(http.MethodPost, resourcesPath); len(requests) != 0 {
		t.Errorf("the failed plan sent %d resource creates", len(requests))
	}
}
