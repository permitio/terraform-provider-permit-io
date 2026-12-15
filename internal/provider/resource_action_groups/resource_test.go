package resource_action_groups_test

import (
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
	"github.com/permitio/terraform-provider-permit-io/internal/provider"
)

var providerFactories = map[string]func() (tfprotov6.ProviderServer, error){
	"permitio": providerserver.NewProtocol6WithError(provider.New("test")()),
}

const (
	schemaPath = "/v2/schema/" + mockpermit.ProjectID + "/" + mockpermit.EnvironmentID
	groupsPath = schemaPath + "/resources/document/action_groups"
	address    = "permitio_resource_action_group.editors"
)

// documentConfig is the document resource, whose actions get IDs 2 to 4 in the
// mock, in key order: read, share and write.
const documentConfig = `
resource "permitio_resource" "document" {
  key  = "document"
  name = "Document"
  actions = {
    read  = { name = "Read" }
    write = { name = "Write" }
    share = { name = "Share" }
  }
}
`

// groupConfig returns the document resource and its editors action group with the
// arguments in arguments, besides resource and key.
func groupConfig(arguments string) string {
	return documentConfig + fmt.Sprintf(`
resource "permitio_resource_action_group" "editors" {
  resource = permitio_resource.document.key
  key      = "editors"
%s
}
`, arguments)
}

// TestActionGroupCreateUpdateDestroy runs permitio_resource_action_group through
// Terraform against the mock Permit API and checks the exact bodies the provider
// sends. The update changes the name and the actions and removes the description
// and the attributes, which it sends as null so that Permit clears them. Each
// apply is followed by a plan with no changes.
func TestActionGroupCreateUpdateDestroy(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Resources, mockpermit.ResourceActionGroups)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: groupConfig(`
  name        = "Editors"
  description = "Read and change documents"
  actions     = ["write", "read"]
  attributes  = jsonencode({ tier = "gold", seats = 9007199254740993 })
`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "id", mockpermit.ObjectID(5)),
					resource.TestCheckResourceAttr(address, "resource_id",
						mockpermit.ObjectID(1)),
					resource.TestCheckResourceAttr(address, "organization_id",
						mockpermit.OrganizationID),
					resource.TestCheckResourceAttr(address, "project_id", mockpermit.ProjectID),
					resource.TestCheckResourceAttr(address, "environment_id",
						mockpermit.EnvironmentID),
					resource.TestCheckResourceAttr(address, "resource", "document"),
					resource.TestCheckResourceAttr(address, "key", "editors"),
					resource.TestCheckResourceAttr(address, "name", "Editors"),
					resource.TestCheckResourceAttr(address, "description",
						"Read and change documents"),
					resource.TestCheckResourceAttr(address, "actions.#", "2"),
					resource.TestCheckTypeSetElemAttr(address, "actions.*", "read"),
					resource.TestCheckTypeSetElemAttr(address, "actions.*", "write"),
					resource.TestCheckResourceAttr(address, "attributes",
						`{"seats":9007199254740993,"tier":"gold"}`),
					m.CheckRequests(http.MethodPost, groupsPath, `{
						"key": "editors", "name": "Editors",
						"description": "Read and change documents",
						"actions": ["read", "write"],
						"attributes": {"tier": "gold", "seats": 9007199254740993}
					}`),
				),
			},
			{
				Config: groupConfig(`
  name    = "Writers"
  actions = ["share", "write"]
`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "id", mockpermit.ObjectID(5)),
					resource.TestCheckResourceAttr(address, "name", "Writers"),
					resource.TestCheckNoResourceAttr(address, "description"),
					resource.TestCheckNoResourceAttr(address, "attributes"),
					resource.TestCheckResourceAttr(address, "actions.#", "2"),
					resource.TestCheckTypeSetElemAttr(address, "actions.*", "share"),
					resource.TestCheckTypeSetElemAttr(address, "actions.*", "write"),
					m.CheckRequests(http.MethodPatch, groupsPath+"/editors", `{
						"name": "Writers", "description": null, "attributes": null,
						"actions": ["share", "write"]
					}`),
					m.CheckStoredJSON("resource_action_groups/document:editors", "description",
						"null"),
					m.CheckStoredJSON("resource_action_groups/document:editors", "attributes",
						"null"),
				),
			},
			{
				Config: groupConfig(`
  name    = "Writers"
  actions = []
`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "actions.#", "0"),
					m.CheckStoredJSON("resource_action_groups/document:editors", "actions",
						"[]"),
				),
			},
		},
	})

	m.AssertRoutesHit(mockpermit.ResourceActionGroups)
}

// TestActionGroupWithoutOptionalArguments checks that a group created without a
// description or attributes sends neither, and that attributes written as an
// empty object stay an empty object in the state, with no change planned.
func TestActionGroupWithoutOptionalArguments(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Resources, mockpermit.ResourceActionGroups)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: groupConfig(`
  name    = "Editors"
  actions = ["read"]
`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckNoResourceAttr(address, "description"),
					resource.TestCheckNoResourceAttr(address, "attributes"),
					m.CheckRequests(http.MethodPost, groupsPath,
						`{"key": "editors", "name": "Editors", "actions": ["read"]}`),
				),
			},
			{
				Config: groupConfig(`
  name       = "Editors"
  actions    = ["read"]
  attributes = jsonencode({})
`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "attributes", "{}"),
					m.CheckRequests(http.MethodPatch, groupsPath+"/editors",
						`{"name": "Editors", "description": null, "actions": ["read"],
						  "attributes": {}}`),
				),
			},
		},
	})
}

// TestActionGroupRestoresChangesMadeOutsideTerraform changes the group's actions,
// name and attributes in the mock, as a change in the Permit UI would, and checks
// that the plan updates the group and the apply sets them back.
func TestActionGroupRestoresChangesMadeOutsideTerraform(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Resources, mockpermit.ResourceActionGroups)
	config := groupConfig(`
  name       = "Editors"
  actions    = ["read", "write"]
  attributes = jsonencode({ tier = "gold" })
`)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: config,
			},
			{
				PreConfig: func() {
					m.SetStored("resource_action_groups/document:editors", map[string]any{
						"name":       "Renamed",
						"actions":    []any{"share"},
						"attributes": map[string]any{"tier": "silver"},
					})
				},
				Config: config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					m.CheckStoredJSON("resource_action_groups/document:editors", "name",
						`"Editors"`),
					m.CheckStoredJSON("resource_action_groups/document:editors", "actions",
						`["read","write"]`),
					m.CheckStoredJSON("resource_action_groups/document:editors", "attributes",
						`{"tier":"gold"}`),
				),
			},
		},
	})
}

// rolesConfig returns the document resource, its action group with key groupKey,
// and a role of the document and a top-level role that each grant the group by
// referring to its key. lifecycle is the group's lifecycle block, or "".
func rolesConfig(groupKey, lifecycle string) string {
	return documentConfig + fmt.Sprintf(`
resource "permitio_resource_action_group" "editors" {
  resource = permitio_resource.document.key
  key      = %q
  name     = "Editors"
  actions  = ["read", "write"]
%s
}

resource "permitio_role" "editor" {
  key         = "editor"
  name        = "Editor"
  resource    = permitio_resource.document.key
  permissions = ["read", permitio_resource_action_group.editors.key]
  extends     = []
}

resource "permitio_role" "manager" {
  key  = "manager"
  name = "Manager"
  permissions = [
    "${permitio_resource.document.key}:${permitio_resource_action_group.editors.key}",
  ]
  extends = []
}
`, groupKey, lifecycle)
}

// TestActionGroupGrantedByRoles runs a group that two roles grant by referring to
// its key: Terraform creates the group before the roles and, on destroy, destroys
// the roles first, so the mock, which fails the test on deleting a group that a
// role still grants, deletes the group last. A change of the group's key with
// create_before_destroy creates the new group, moves both grants to it and then
// deletes the old group.
func TestActionGroupGrantedByRoles(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Resources, mockpermit.Roles, mockpermit.ResourceRoles,
		mockpermit.ResourceActionGroups)
	const lifecycle = `
  lifecycle {
    create_before_destroy = true
  }`

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: rolesConfig("editors", lifecycle),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckTypeSetElemAttr("permitio_role.editor", "permissions.*",
						"editors"),
					resource.TestCheckTypeSetElemAttr("permitio_role.manager",
						"permissions.*", "document:editors"),
				),
			},
			{
				Config:   rolesConfig("editors", lifecycle),
				PlanOnly: true,
			},
			{
				Config: rolesConfig("writers", lifecycle),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address,
							plancheck.ResourceActionCreateBeforeDestroy),
						plancheck.ExpectResourceAction("permitio_role.editor",
							plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					m.CheckStoredJSON("resource_roles/document:editor", "permissions",
						`["read","writers"]`),
					m.CheckStoredJSON("roles/manager", "permissions", `["document:writers"]`),
					m.CheckStored("resource_action_groups/document:writers",
						"resource_roles/document:editor", "resources/document", "roles/manager"),
				),
			},
		},
	})
}

// TestActionGroupCreateConflictGivesTheImportCommand creates a group whose key the
// resource already holds, as a group and as an action, which the API answers with
// a 409, and checks that the error gives the command that imports the group.
func TestActionGroupCreateConflictGivesTheImportCommand(t *testing.T) {
	tests := map[string]string{
		"key of another group": groupConfig(`
  name    = "Editors"
  actions = ["read"]
`) + `
resource "permitio_resource_action_group" "copy" {
  resource = permitio_resource.document.key
  key      = "editors"
  name     = "Editors"
  actions  = ["read"]
}
`,
		"key of an action": documentConfig + `
resource "permitio_resource_action_group" "editors" {
  resource = permitio_resource.document.key
  key      = "read"
  name     = "Readers"
  actions  = ["read"]
}
`,
	}
	for name, config := range tests {
		t.Run(name, func(t *testing.T) {
			m := mockpermit.New(t, mockpermit.Resources, mockpermit.ResourceActionGroups)
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: providerFactories,
				CheckDestroy:             m.CheckEmpty,
				Steps: []resource.TestStep{
					{
						Config: config,
						ExpectError: regexp.MustCompile(`(?s)Unable to create resource ` +
							`action group.*409 Conflict.*` + wordsPattern(`To manage it `+
							`with Terraform, import it instead of creating it, with an `+
							`import block or with: terraform import `+
							`permitio_resource_action_group.<name>`) + `\s+"document:` +
							`(editors|read)"\s+` + wordsPattern(`Or the resource has an `+
							`action with this key`)),
					},
				},
			})
		})
	}
}

// TestActionGroupDeleteErrorSaysToRemoveGrants answers the group's delete with an
// error and checks that the diagnostic gives the API's answer and says to remove
// the grants of the roles first, and that the group stays in the state.
func TestActionGroupDeleteErrorSaysToRemoveGrants(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Resources, mockpermit.ResourceActionGroups)
	config := groupConfig(`
  name    = "Editors"
  actions = ["read"]
`)
	var stop func()

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: config,
			},
			{
				PreConfig: func() {
					stop = m.FailRequests(http.MethodDelete, groupsPath+"/editors",
						http.StatusConflict, 0)
				},
				Config:  config,
				Destroy: true,
				ExpectError: regexp.MustCompile(`(?s)Unable to delete resource action group.*` +
					wordsPattern(`"document:editors": 409 Conflict`) + `.*` +
					wordsPattern("Permit does not delete an action group that a role still "+
						"grants. If a role grants it, remove the group's key from the "+
						"permissions of every role")),
			},
			{
				PreConfig: func() { stop() },
				Config:    config,
				PlanOnly:  true,
			},
		},
	})
}

// wordsPattern matches text with any run of spaces in place of each space, so that
// it matches the line breaks Terraform wraps a diagnostic with.
func wordsPattern(text string) string {
	return strings.Join(strings.Fields(regexp.QuoteMeta(text)), `\s+`)
}

// TestActionGroupInvalidArguments checks the plan-time errors of the arguments a
// configuration can get wrong: attributes that are not a JSON object, and actions
// left out. The tests of package provider check the resource named by ID.
func TestActionGroupInvalidArguments(t *testing.T) {
	mockpermit.New(t)
	tests := []struct {
		name, config string
		wantError    *regexp.Regexp
	}{
		{
			name: "attributes not an object",
			config: `
resource "permitio_resource_action_group" "editors" {
  resource   = "document"
  key        = "editors"
  name       = "Editors"
  actions    = ["read"]
  attributes = jsonencode(["gold"])
}
`,
			wantError: regexp.MustCompile(`Invalid action group attributes`),
		},
		{
			name: "actions missing",
			config: `
resource "permitio_resource_action_group" "editors" {
  resource = "document"
  key      = "editors"
  name     = "Editors"
}
`,
			wantError: regexp.MustCompile(`The argument "actions" is required`),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: providerFactories,
				Steps: []resource.TestStep{
					{
						Config:      tt.config,
						PlanOnly:    true,
						ExpectError: tt.wantError,
					},
				},
			})
		})
	}
}
