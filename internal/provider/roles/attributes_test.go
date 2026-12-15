package roles_test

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

// roleAttributesScope is a kind of role: top-level, or a role of the document.
type roleAttributesScope struct {
	name string
	// resource is the HCL that scopes the role to the document, or empty.
	resource string
	routes   mockpermit.Routes
	// path is the path of the role's collection.
	path string
	// importID is the import ID of the role with key "auditor".
	importID string
}

var roleAttributesScopes = []roleAttributesScope{
	{name: "top-level", routes: mockpermit.Roles, path: rolesPath, importID: "auditor"},
	{
		name: "resource", resource: "resource = permitio_resource.document.key",
		routes: mockpermit.ResourceRoles, path: resourceRolesPath,
		importID: "document:auditor",
	},
}

// auditorConfig returns the configuration of the auditor role in scope, with name
// and the HCL line attributes, which may be empty.
func auditorConfig(scope roleAttributesScope, name, attributes string) string {
	return documentConfig + fmt.Sprintf(`
resource "permitio_role" "auditor" {
  key  = "auditor"
  name = %q
  %s
  %s
}
`, name, scope.resource, attributes)
}

// TestRoleAttributes runs the attributes of a top-level role and of a resource role
// through Terraform against the mock Permit API: the create sends them with their
// numbers as written, a change sends the new object, the import reads them back,
// removing the argument plans nothing and keeps them, an update of the role's name
// sends them as they are, and jsonencode({}) sends null, which clears them.
func TestRoleAttributes(t *testing.T) {
	for _, scope := range roleAttributesScopes {
		t.Run(scope.name, func(t *testing.T) {
			m := mockpermit.New(t, mockpermit.Resources, scope.routes)
			const address = "permitio_role.auditor"
			path := scope.path + "/auditor"
			attributesPath := tfjsonpath.New("attributes")

			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: providerFactories,
				CheckDestroy:             m.CheckEmpty,
				Steps: []resource.TestStep{
					{
						Config: auditorConfig(scope, "Auditor",
							`attributes = jsonencode({ tier = "gold", quota = 9007199254740993 })`),
						Check: resource.ComposeAggregateTestCheckFunc(
							resource.TestCheckResourceAttr(address, "attributes",
								`{"quota":9007199254740993,"tier":"gold"}`),
							m.CheckRequests(http.MethodPost, scope.path,
								`{"key": "auditor", "name": "Auditor", "permissions": [],
								  "extends": [],
								  "attributes": {"tier": "gold", "quota": 9007199254740993}}`),
						),
					},
					{
						Config: auditorConfig(scope, "Auditor",
							`attributes = jsonencode({ tier = "silver", regions = ["eu"] })`),
						ConfigPlanChecks: resource.ConfigPlanChecks{
							PreApply: []plancheck.PlanCheck{
								plancheck.ExpectResourceAction(address,
									plancheck.ResourceActionUpdate),
							},
						},
						Check: resource.ComposeAggregateTestCheckFunc(
							resource.TestCheckResourceAttr(address, "attributes",
								`{"regions":["eu"],"tier":"silver"}`),
							m.CheckRequests(http.MethodPatch, path,
								`{"name": "Auditor",
								  "attributes": {"tier": "silver", "regions": ["eu"]}}`),
						),
					},
					{
						ResourceName:      address,
						ImportState:       true,
						ImportStateId:     scope.importID,
						ImportStateVerify: true,
					},
					{
						Config: auditorConfig(scope, "Auditor", ""),
						ConfigPlanChecks: resource.ConfigPlanChecks{
							PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
						},
						ConfigStateChecks: []statecheck.StateCheck{
							statecheck.ExpectKnownValue(address, attributesPath,
								knownvalue.StringExact(`{"regions":["eu"],"tier":"silver"}`)),
						},
					},
					{
						Config: auditorConfig(scope, "Chief auditor", ""),
						ConfigStateChecks: []statecheck.StateCheck{
							statecheck.ExpectKnownValue(address, attributesPath,
								knownvalue.StringExact(`{"regions":["eu"],"tier":"silver"}`)),
						},
						Check: m.CheckRequests(http.MethodPatch, path,
							`{"name": "Auditor",
							  "attributes": {"tier": "silver", "regions": ["eu"]}}`,
							`{"name": "Chief auditor",
							  "attributes": {"tier": "silver", "regions": ["eu"]}}`),
					},
					{
						Config: auditorConfig(scope, "Chief auditor",
							`attributes = jsonencode({})`),
						ConfigPlanChecks: resource.ConfigPlanChecks{
							PreApply: []plancheck.PlanCheck{
								plancheck.ExpectResourceAction(address,
									plancheck.ResourceActionUpdate),
							},
							PostApplyPostRefresh: []plancheck.PlanCheck{
								plancheck.ExpectEmptyPlan(),
							},
						},
						ConfigStateChecks: []statecheck.StateCheck{
							statecheck.ExpectKnownValue(address, attributesPath,
								knownvalue.StringExact(`{}`)),
						},
						Check: m.CheckRequests(http.MethodPatch, path,
							`{"name": "Auditor",
							  "attributes": {"tier": "silver", "regions": ["eu"]}}`,
							`{"name": "Chief auditor",
							  "attributes": {"tier": "silver", "regions": ["eu"]}}`,
							`{"name": "Chief auditor", "attributes": null}`),
					},
				},
			})
		})
	}
}

// TestRoleAttributesEmptyObject checks that attributes set to an empty object are
// left out of the create and stay an empty object in the state, that removing the
// argument then plans nothing, and that a role created without the argument has
// null attributes and leaves them out of an update.
func TestRoleAttributesEmptyObject(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Resources, mockpermit.Roles)
	const address = "permitio_role.auditor"
	scope := roleAttributesScopes[0]

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: auditorConfig(scope, "Auditor", `attributes = jsonencode({})`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "attributes", `{}`),
					m.CheckRequests(http.MethodPost, rolesPath,
						`{"key": "auditor", "name": "Auditor", "permissions": [],
						  "extends": []}`),
				),
			},
			{
				Config: auditorConfig(scope, "Auditor", ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(address, tfjsonpath.New("attributes"),
						knownvalue.StringExact(`{}`)),
				},
			},
		},
	})
}

// TestRoleAttributesLeftOut checks that a role created without attributes has null
// attributes in the state and leaves them out of the create and of an update.
func TestRoleAttributesLeftOut(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Resources, mockpermit.Roles)
	const address = "permitio_role.auditor"
	scope := roleAttributesScopes[0]
	nullAttributes := []statecheck.StateCheck{
		statecheck.ExpectKnownValue(address, tfjsonpath.New("attributes"), knownvalue.Null()),
	}

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config:            auditorConfig(scope, "Auditor", ""),
				ConfigStateChecks: nullAttributes,
				Check: m.CheckRequests(http.MethodPost, rolesPath,
					`{"key": "auditor", "name": "Auditor", "permissions": [], "extends": []}`),
			},
			{
				Config:            auditorConfig(scope, "Chief auditor", ""),
				ConfigStateChecks: nullAttributes,
				Check: m.CheckRequests(http.MethodPatch, rolesPath+"/auditor",
					`{"name": "Chief auditor"}`),
			},
		},
	})
}

// TestRoleAttributesDataSource reads the attributes of a top-level role and of a
// resource role through the permitio_role data source, and null for a role that
// has none.
func TestRoleAttributesDataSource(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Resources, mockpermit.Roles, mockpermit.ResourceRoles)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: documentConfig + `
resource "permitio_role" "auditor" {
  key        = "auditor"
  name       = "Auditor"
  attributes = jsonencode({ tier = "gold", level = 3 })
}

resource "permitio_role" "reader" {
  key        = "reader"
  name       = "Reader"
  resource   = permitio_resource.document.key
  attributes = jsonencode({ team = { id = 7 } })
}

resource "permitio_role" "plain" {
  key  = "plain"
  name = "Plain"
}

data "permitio_role" "auditor" {
  key = permitio_role.auditor.key
}

data "permitio_role" "reader" {
  key      = permitio_role.reader.key
  resource = permitio_resource.document.key
}

data "permitio_role" "plain" {
  key = permitio_role.plain.key
}
`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("data.permitio_role.auditor", "attributes",
						`{"level":3,"tier":"gold"}`),
					resource.TestCheckResourceAttr("data.permitio_role.reader", "attributes",
						`{"team":{"id":7}}`),
				),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("data.permitio_role.plain",
						tfjsonpath.New("attributes"), knownvalue.Null()),
				},
			},
		},
	})
}

// TestRoleAttributesNotAnObject checks that attributes that are valid JSON but not
// an object fail the plan, before any request.
func TestRoleAttributesNotAnObject(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Resources, mockpermit.Roles)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: auditorConfig(roleAttributesScopes[0], "Auditor",
					`attributes = jsonencode(["gold"])`),
				ExpectError: regexp.MustCompile(`attributes must be a JSON object(.|\n)*not\s+an\s+array`),
			},
		},
	})
	if requests := m.Requests(http.MethodPost, rolesPath); len(requests) != 0 {
		t.Errorf("the failed plan sent %d role creates", len(requests))
	}
}

// TestRoleAttributesBeyondFloat64 pins how an integer beyond 2^53 reads back. The
// role keeps the digits the configuration wrote, because a read that decodes to
// the same object keeps the prior value. The data source has no prior value, and
// the provider decodes the API's answer with each number as a float64, as it does
// for every JSON attribute, so it returns the integer rounded.
func TestRoleAttributesBeyondFloat64(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Resources, mockpermit.Roles)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: auditorConfig(roleAttributesScopes[0], "Auditor",
					`attributes = jsonencode({ quota = 9007199254740993 })`) + `
data "permitio_role" "auditor" {
  key = permitio_role.auditor.key
}
`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("permitio_role.auditor", "attributes",
						`{"quota":9007199254740993}`),
					resource.TestCheckResourceAttr("data.permitio_role.auditor", "attributes",
						`{"quota":9007199254740992}`),
				),
			},
		},
	})
}
