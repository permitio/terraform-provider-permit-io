package provider

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
)

const (
	mockSchemaPath = "/v2/schema/" + mockpermit.ProjectID + "/" + mockpermit.EnvironmentID
	mockFactsPath  = "/v2/facts/" + mockpermit.ProjectID + "/" + mockpermit.EnvironmentID
	// mockElementsPath is where the mock serves the Elements configs.
	mockElementsPath = "/v2/elements/" + mockpermit.ProjectID + "/" + mockpermit.EnvironmentID
	// mockEnvironmentsPath is where the environments of the mock's project are.
	mockEnvironmentsPath = "/v2/projects/" + mockpermit.ProjectID + "/envs"
	// mockAPIKeysPath is where the mock serves the API keys.
	mockAPIKeysPath = "/v2/api-key" //nolint:gosec // G101: a URL path, not a key.
	// mockPolicyReposPath is where the policy repositories of the mock's project are.
	mockPolicyReposPath = "/v2/projects/" + mockpermit.ProjectID + "/repos"
)

// deletedObjectCase is one resource type in the tests of objects deleted outside
// Terraform: a configuration whose object at address is that resource type, with
// what it depends on, and where the mock keeps the object.
type deletedObjectCase struct {
	name   string
	routes []mockpermit.Routes
	// setup adds the objects the configuration does not create, such as the users
	// of role assignments.
	setup  func(m *mockpermit.Server)
	config string
	// address is the resource that is deleted outside Terraform. Nothing in the
	// configuration depends on it.
	address string
	// stored is the object at address, written "collection/key" as the mock's
	// StoredKeys lists it.
	stored string
	// goneBeforeDestroy is what the delete test removes from the mock, so that the
	// request that deletes the object at address gets a 404. It is stored alone
	// unless the API answers that request with a 404 only when another object is
	// gone too.
	goneBeforeDestroy []string
	// readPath is the path of the GET request that reads the object at address.
	// ${name} in it stands for the object's state attribute name.
	readPath string
	// readsBefore is how many requests to readPath a refresh sends for other
	// objects before the one for the object at address.
	readsBefore int
	// deletePath is the path of the request that deletes the object at address.
	deletePath string
	// deleteMethod is the method of that request, DELETE when it is empty.
	deleteMethod string
	// createSendsDeleteRequest is set when creating the object sends a request with
	// deleteMethod to deletePath too, as setting the conditions of a role and
	// resetting them do.
	createSendsDeleteRequest bool
	// destroyMakesNoRequest is set for a resource type whose Delete sends no request,
	// because the API has no delete for its object, such as an email configuration.
	// Destroy then drops the object from the state only, and the object stays in the
	// mock.
	destroyMakesNoRequest bool
	// kept are the objects setup added, which are left after destroy unless the
	// delete test removes them.
	kept []string
}

// method returns the method of the request that deletes the case's object.
func (c deletedObjectCase) method() string {
	if c.deleteMethod == "" {
		return http.MethodDelete
	}
	return c.deleteMethod
}

// afterDestroy returns the objects the mock holds after a destroy that is not
// preceded by an out-of-band delete: the kept objects, and the case's own object
// when its Delete sends no request, so the object stays in the mock.
func (c deletedObjectCase) afterDestroy() []string {
	remaining := slices.Clone(c.kept)
	if c.destroyMakesNoRequest {
		remaining = append(remaining, c.stored)
	}
	return remaining
}

// TestReadRemovesObjectsDeletedOutsideTerraform deletes each resource type's object
// in the mock after it is created, and checks that the next plan creates it again
// instead of failing to read it.
func TestReadRemovesObjectsDeletedOutsideTerraform(t *testing.T) {
	for _, c := range deletedObjectCases() {
		t.Run(c.name, func(t *testing.T) {
			m := mockpermit.New(t, c.routes...)
			c.setup(m)

			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				CheckDestroy:             m.CheckStored(c.afterDestroy()...),
				Steps: []resource.TestStep{
					{
						Config: c.config,
						Check:  checkMockHolds(m, c.stored),
					},
					{
						PreConfig: func() { m.DeleteStored(c.stored) },
						Config:    c.config,
						ConfigPlanChecks: resource.ConfigPlanChecks{
							PreApply: []plancheck.PlanCheck{
								plancheck.ExpectResourceAction(c.address,
									plancheck.ResourceActionCreate),
							},
						},
						Check: checkMockHolds(m, c.stored),
					},
				},
			})
		})
	}
}

// TestDeleteSucceedsWhenObjectIsAlreadyGone deletes each resource type's object in
// the mock after it is created, and checks that destroy, which does not refresh
// first, sends the delete, takes the API's 404 as done, and succeeds. The plans
// skip refreshing too, so that the test does not depend on how Read treats a 404.
func TestDeleteSucceedsWhenObjectIsAlreadyGone(t *testing.T) {
	for _, c := range deletedObjectCases() {
		t.Run(c.name, func(t *testing.T) {
			m := mockpermit.New(t, c.routes...)
			c.setup(m)
			gone := c.goneBeforeDestroy
			if gone == nil {
				gone = []string{c.stored}
			}
			kept := slices.DeleteFunc(slices.Clone(c.kept), func(stored string) bool {
				return slices.Contains(gone, stored)
			})
			createRequests := 0
			if c.createSendsDeleteRequest {
				createRequests = 1
			}
			// Destroy sends one delete, unless the object has no delete: then it drops
			// the object from the state only and sends none.
			deleteRequests := createRequests + 1
			if c.destroyMakesNoRequest {
				deleteRequests = createRequests
			}

			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				AdditionalCLIOptions: &resource.AdditionalCLIOptions{
					Plan: resource.PlanOptions{NoRefresh: true},
				},
				CheckDestroy: resource.ComposeAggregateTestCheckFunc(
					m.CheckStored(kept...),
					checkRequestCount(m, c.method(), c.deletePath, deleteRequests),
				),
				Steps: []resource.TestStep{
					{
						Config: c.config,
						Check: resource.ComposeAggregateTestCheckFunc(
							checkMockHolds(m, c.stored),
							checkRequestCount(m, c.method(), c.deletePath, createRequests),
							func(*terraform.State) error {
								m.DeleteStored(gone...)
								return nil
							},
							checkMockLacks(m, gone...),
						),
					},
				},
			})
		})
	}
}

// serverErrorPattern matches the diagnostic for the failed operation on object
// when the API answers with the 500 that FailRequests answers with: its summary,
// then a detail that names the operation on object and gives the status and
// message of the API's answer, after any context the provider adds.
func serverErrorPattern(operation, object string) *regexp.Regexp {
	return regexp.MustCompile(summaryPattern(operation, object) + `(?s:.*?)` +
		wordsPattern("Unable to "+operation+" "+object+":") + `(?s:.*?)` +
		wordsPattern("500 Internal Server Error: object not found"))
}

// TestReadAndDeleteFailOnOtherErrors answers each resource type's read, then its
// delete, with a 500 that carries the body of a 404, and checks that the provider
// takes neither for an object deleted outside Terraform: the refresh and the
// destroy fail with an error that names the object, and the object stays in
// state, so the plans after them are empty.
func TestReadAndDeleteFailOnOtherErrors(t *testing.T) {
	errCases := apiErrorCases()
	for _, c := range deletedObjectCases() {
		t.Run(c.name, func(t *testing.T) {
			errCase, ok := errCases[c.name]
			if !ok {
				t.Fatalf("no API error case for %s", c.name)
			}
			m := mockpermit.New(t, c.routes...)
			c.setup(m)
			var readPath string
			var stop func()

			steps := []resource.TestStep{
				{
					Config: c.config,
					Check: resource.ComposeAggregateTestCheckFunc(
						checkMockHolds(m, c.stored),
						expandStatePath(c.address, c.readPath, &readPath),
					),
				},
				{
					PreConfig: func() {
						stop = m.FailRequests(http.MethodGet, readPath,
							http.StatusInternalServerError, c.readsBefore)
					},
					RefreshState: true,
					ExpectError:  serverErrorPattern("read", errCase.object),
				},
				{
					PreConfig: func() { stop() },
					Config:    c.config,
					PlanOnly:  true,
				},
			}
			// A resource type whose Delete sends no request cannot have its delete
			// fail, so the delete-failure steps apply only to the others.
			if !c.destroyMakesNoRequest {
				steps = append(steps,
					resource.TestStep{
						PreConfig: func() {
							stop = m.FailRequests(c.method(), c.deletePath,
								http.StatusInternalServerError, 0)
						},
						Config:      c.config,
						Destroy:     true,
						ExpectError: serverErrorPattern("delete", errCase.object),
					},
					resource.TestStep{
						PreConfig: func() { stop() },
						Config:    c.config,
						PlanOnly:  true,
					},
				)
			}

			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				CheckDestroy:             m.CheckStored(c.afterDestroy()...),
				Steps:                    steps,
			})
		})
	}
}

// updateOnlyResourceTypes are the resource types the Permit API has no delete for:
// it ships the object and only reads and updates it. The deleted object tests do
// not cover them, because destroying one sends no request and leaves it in Permit,
// so there is no out-of-band deletion to detect. Their replacement and no-op-delete
// behaviour is covered in their own packages and in immutableAttributesCases.
var updateOnlyResourceTypes = map[string]bool{"permitio_email_template": true}

// TestDeletedObjectCasesCoverEveryResource checks that the tests above have a case
// for each resource type the provider serves, apart from the update-only ones, and
// only for those.
func TestDeletedObjectCasesCoverEveryResource(t *testing.T) {
	var served []string
	for _, newResource := range (&PermitProvider{}).Resources(context.Background()) {
		var metadata fwresource.MetadataResponse
		newResource().Metadata(context.Background(),
			fwresource.MetadataRequest{ProviderTypeName: "permitio"}, &metadata)
		if updateOnlyResourceTypes[metadata.TypeName] {
			continue
		}
		served = append(served, metadata.TypeName)
	}
	var covered []string
	for _, c := range deletedObjectCases() {
		resourceType, _, _ := strings.Cut(c.address, ".")
		covered = append(covered, resourceType)
	}
	slices.Sort(served)
	slices.Sort(covered)
	if len(served) == 0 || !slices.Equal(covered, served) {
		t.Errorf("deleted object cases cover %q, want one case for each resource type %q",
			covered, served)
	}
}

// expandStatePath sets expanded to path with each ${name} in it replaced by the
// state attribute name of the resource at address. It fails when the resource or
// an attribute is not in state.
func expandStatePath(address, path string, expanded *string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		state, ok := s.RootModule().Resources[address]
		if !ok || state.Primary == nil {
			return fmt.Errorf("%s is not in state", address)
		}
		var missing []string
		*expanded = os.Expand(path, func(name string) string {
			value, ok := state.Primary.Attributes[name]
			if !ok || value == "" {
				missing = append(missing, name)
			}
			return value
		})
		if len(missing) > 0 {
			return fmt.Errorf("%s has no %q in state to expand %s", address, missing, path)
		}
		return nil
	}
}

// checkMockHolds fails unless the mock holds the object stored.
func checkMockHolds(m *mockpermit.Server, stored string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		if keys := m.StoredKeys(); !slices.Contains(keys, stored) {
			return fmt.Errorf("the mock does not hold %s; it holds %q", stored, keys)
		}
		return nil
	}
}

// checkMockLacks fails while the mock holds any of the objects gone.
func checkMockLacks(m *mockpermit.Server, gone ...string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		for _, stored := range m.StoredKeys() {
			if slices.Contains(gone, stored) {
				return fmt.Errorf("the mock still holds %s", stored)
			}
		}
		return nil
	}
}

// checkRequestCount fails unless the mock has received want requests with this
// method and path.
func checkRequestCount(m *mockpermit.Server, method, path string, want int) resource.TestCheckFunc {
	return func(*terraform.State) error {
		if got := len(m.Requests(method, path)); got != want {
			return fmt.Errorf("%s %s: got %d requests, want %d", method, path, got, want)
		}
		return nil
	}
}

func noSetup(*mockpermit.Server) {}

func addAlice(m *mockpermit.Server) {
	m.AddUser(`{"key": "alice", "email": "alice@example.com"}`)
}

// deletedObjectCases returns one case for each of the provider's resource types.
func deletedObjectCases() []deletedObjectCase {
	return []deletedObjectCase{
		{
			name:       "resource",
			routes:     []mockpermit.Routes{mockpermit.Resources},
			setup:      noSetup,
			config:     documentResourceConfig,
			address:    "permitio_resource.document",
			readPath:   mockSchemaPath + "/resources/document",
			stored:     "resources/document",
			deletePath: mockSchemaPath + "/resources/document",
		},
		{
			name:   "role",
			routes: []mockpermit.Routes{mockpermit.Roles},
			setup:  noSetup,
			config: `
resource "permitio_role" "admin" {
  key         = "admin"
  name        = "Admin"
  permissions = []
  extends     = []
}
`,
			address:    "permitio_role.admin",
			readPath:   mockSchemaPath + "/roles/admin",
			stored:     "roles/admin",
			deletePath: mockSchemaPath + "/roles/admin",
		},
		{
			name:       "user set",
			routes:     []mockpermit.Routes{mockpermit.ConditionSets},
			setup:      noSetup,
			config:     reviewersUserSetConfig,
			address:    "permitio_user_set.reviewers",
			readPath:   mockSchemaPath + "/condition_sets/reviewers",
			stored:     "condition_sets/reviewers",
			deletePath: mockSchemaPath + "/condition_sets/reviewers",
		},
		{
			name:       "resource set",
			routes:     []mockpermit.Routes{mockpermit.Resources, mockpermit.ConditionSets},
			setup:      noSetup,
			config:     documentResourceConfig + draftsResourceSetConfig,
			address:    "permitio_resource_set.drafts",
			readPath:   mockSchemaPath + "/condition_sets/drafts",
			stored:     "condition_sets/drafts",
			deletePath: mockSchemaPath + "/condition_sets/drafts",
		},
		{
			name: "condition set rule",
			routes: []mockpermit.Routes{
				mockpermit.Resources, mockpermit.ConditionSets, mockpermit.ConditionSetRules,
			},
			setup: noSetup,
			config: documentResourceConfig + reviewersUserSetConfig + draftsResourceSetConfig + `
resource "permitio_condition_set_rule" "reviewers_read_drafts" {
  user_set     = permitio_user_set.reviewers.key
  permission   = "${permitio_resource.document.key}:read"
  resource_set = permitio_resource_set.drafts.key
}
`,
			address:  "permitio_condition_set_rule.reviewers_read_drafts",
			readPath: mockFactsPath + "/set_rules",
			stored:   "set_rules/reviewers,document:read,drafts",
			// The API skips unassigning a permission that is not granted, and
			// answers 404 when the user set is gone, which takes its rules with it.
			goneBeforeDestroy: []string{
				"set_rules/reviewers,document:read,drafts", "condition_sets/reviewers",
			},
			deletePath: mockFactsPath + "/set_rules",
		},
		{
			name:   "proxy config",
			routes: []mockpermit.Routes{mockpermit.ProxyConfigs},
			setup:  noSetup,
			config: `
resource "permitio_proxy_config" "billing" {
  key            = "billing"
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
      action      = "read"
    },
  ]
}
`,
			address:    "permitio_proxy_config.billing",
			readPath:   mockFactsPath + "/proxy_configs/billing",
			stored:     "proxy_configs/billing",
			deletePath: mockFactsPath + "/proxy_configs/billing",
		},
		{
			name:    "relation",
			routes:  []mockpermit.Routes{mockpermit.Resources, mockpermit.ResourceRelations},
			setup:   noSetup,
			config:  folderAndFileConfig + parentRelationConfig,
			address: "permitio_relation.parent",
			// Read looks the relation up by the ID of its object resource.
			readPath:   mockSchemaPath + "/resources/${object_resource_id}/relations/parent",
			stored:     "relations/file:parent",
			deletePath: mockSchemaPath + "/resources/file/relations/parent",
		},
		{
			name: "role derivation",
			routes: []mockpermit.Routes{
				mockpermit.Resources, mockpermit.ResourceRoles, mockpermit.ResourceRelations,
				mockpermit.ImplicitGrants,
			},
			setup:   noSetup,
			config:  derivedEditorConfig,
			address: "permitio_role_derivation.manager_edits_files",
			// The editor role's own read, which the derivation depends on, comes first.
			readPath:    mockSchemaPath + "/resources/file/roles/editor",
			readsBefore: 1,
			stored:      "implicit_grants/file:editor:folder:manager:parent",
			deletePath:  mockSchemaPath + "/resources/file/roles/editor/implicit_grants",
		},
		{
			name:       "tenant",
			routes:     []mockpermit.Routes{mockpermit.Tenants},
			setup:      noSetup,
			config:     acmeTenantConfig,
			address:    "permitio_tenant.acme",
			readPath:   mockFactsPath + "/tenants/acme",
			stored:     "tenants/acme",
			deletePath: mockFactsPath + "/tenants/acme",
		},
		{
			name:   "user attribute",
			routes: []mockpermit.Routes{mockpermit.ResourceAttributes},
			setup:  noSetup,
			config: `
resource "permitio_user_attribute" "department" {
  key         = "department"
  type        = "string"
  description = "The user's department"
}
`,
			address:    "permitio_user_attribute.department",
			readPath:   mockSchemaPath + "/resources/__user/attributes/department",
			stored:     "resource_attributes/__user:department",
			deletePath: mockSchemaPath + "/resources/__user/attributes/department",
		},
		{
			name:   "tenant attribute",
			routes: []mockpermit.Routes{mockpermit.TenantAttributes},
			setup:  noSetup,
			config: `
resource "permitio_tenant_attribute" "tier" {
  key         = "tier"
  type        = "string"
  description = "The tenant's subscription tier"
}
`,
			address:    "permitio_tenant_attribute.tier",
			readPath:   mockSchemaPath + "/resources/__tenant/attributes/tier",
			stored:     "resource_attributes/__tenant:tier",
			deletePath: mockSchemaPath + "/resources/__tenant/attributes/tier",
		},
		{
			name: "role assignment",
			routes: []mockpermit.Routes{
				mockpermit.Roles, mockpermit.Tenants, mockpermit.RoleAssignments,
			},
			setup: addAlice,
			config: acmeTenantConfig + `
resource "permitio_role" "editor" {
  key         = "editor"
  name        = "Editor"
  permissions = []
  extends     = []
}

resource "permitio_role_assignment" "alice" {
  user   = "alice"
  role   = permitio_role.editor.key
  tenant = permitio_tenant.acme.key
}
`,
			address:    "permitio_role_assignment.alice",
			readPath:   mockFactsPath + "/role_assignments",
			stored:     "role_assignments/alice:editor:acme:",
			deletePath: mockFactsPath + "/users/alice/roles",
			kept:       []string{"users/alice"},
		},
		{
			name: "resource instance",
			routes: []mockpermit.Routes{
				mockpermit.Resources, mockpermit.Tenants, mockpermit.ResourceInstances,
			},
			setup:      noSetup,
			config:     documentResourceConfig + acmeTenantConfig + handbookInstanceConfig,
			address:    "permitio_resource_instance.handbook",
			readPath:   mockFactsPath + "/resource_instances/document:handbook",
			stored:     "resource_instances/document:handbook",
			deletePath: mockFactsPath + "/resource_instances/document:handbook",
		},
		{
			name: "resource instance role assignment",
			routes: []mockpermit.Routes{
				mockpermit.Resources, mockpermit.ResourceRoles, mockpermit.Tenants,
				mockpermit.ResourceInstances, mockpermit.RoleAssignments,
			},
			setup: addAlice,
			config: documentResourceConfig + acmeTenantConfig + handbookInstanceConfig +
				documentReaderRoleConfig + `
resource "permitio_resource_instance_role_assignment" "alice" {
  user              = "alice"
  role              = permitio_role.reader.key
  resource          = permitio_resource.document.key
  resource_instance = permitio_resource_instance.handbook.key
  tenant            = permitio_tenant.acme.key
}
`,
			address:    "permitio_resource_instance_role_assignment.alice",
			readPath:   mockFactsPath + "/role_assignments",
			stored:     "role_assignments/alice:reader:acme:document:handbook",
			deletePath: mockFactsPath + "/users/alice/roles",
			kept:       []string{"users/alice"},
		},
		{
			name: "group resource instance role assignment",
			routes: []mockpermit.Routes{
				mockpermit.Resources, mockpermit.ResourceRoles, mockpermit.Tenants,
				mockpermit.ResourceInstances, mockpermit.GroupRoles,
			},
			setup: func(m *mockpermit.Server) { m.AddGroup("readers", "acme") },
			config: documentResourceConfig + acmeTenantConfig + handbookInstanceConfig +
				documentReaderRoleConfig + `
resource "permitio_group_resource_instance_role_assignment" "readers" {
  group             = "readers"
  role              = permitio_role.reader.key
  resource          = permitio_resource.document.key
  resource_instance = permitio_resource_instance.handbook.key
  tenant            = permitio_tenant.acme.key
}
`,
			address:  "permitio_group_resource_instance_role_assignment.readers",
			readPath: mockSchemaPath + "/groups/readers/roles",
			stored:   "group_roles/group:readers:reader:document:handbook:acme",
			// What the API answers to removing a role the group does not have is
			// unconfirmed. It answers 404 when the group is gone, which takes its
			// roles with it.
			goneBeforeDestroy: []string{
				"group_roles/group:readers:reader:document:handbook:acme",
				"groups/group:readers",
			},
			deletePath: mockSchemaPath + "/groups/readers/roles",
			kept:       []string{"groups/group:readers"},
		},
		{
			name: "resource action group",
			routes: []mockpermit.Routes{
				mockpermit.Resources, mockpermit.ResourceActionGroups,
			},
			setup:      noSetup,
			config:     documentResourceConfig + editorsActionGroupConfig,
			address:    "permitio_resource_action_group.editors",
			readPath:   mockSchemaPath + "/resources/document/action_groups/editors",
			stored:     "resource_action_groups/document:editors",
			deletePath: mockSchemaPath + "/resources/document/action_groups/editors",
		},
		{
			name:       "user",
			routes:     []mockpermit.Routes{mockpermit.Users},
			setup:      noSetup,
			config:     ciUserConfig,
			address:    "permitio_user.ci",
			readPath:   mockFactsPath + "/users/ci-bot",
			stored:     "users/ci-bot",
			deletePath: mockFactsPath + "/users/ci-bot",
		},
		{
			name: "relationship tuple",
			routes: []mockpermit.Routes{
				mockpermit.Resources, mockpermit.Tenants, mockpermit.ResourceRelations,
				mockpermit.ResourceInstances, mockpermit.RelationshipTuples,
			},
			setup: noSetup,
			config: folderAndFileConfig + parentRelationConfig + acmeTenantConfig +
				reportsHoldsMemoConfig,
			address:  "permitio_relationship_tuple.reports_holds_memo",
			readPath: mockFactsPath + "/relationship_tuples",
			stored:   "relationship_tuples/file:memo#parent@folder:reports",
			// The API answers the delete of a tuple with a 404 when an instance is gone.
			goneBeforeDestroy: []string{
				"relationship_tuples/file:memo#parent@folder:reports",
				"resource_instances/folder:reports",
			},
			deletePath: mockFactsPath + "/relationship_tuples",
		},
		{
			name: "group",
			routes: []mockpermit.Routes{
				mockpermit.Resources, mockpermit.ResourceRoles, mockpermit.Tenants,
				mockpermit.Groups,
			},
			setup:      noSetup,
			config:     engineeringGroupConfig,
			address:    "permitio_group.engineering",
			readPath:   mockSchemaPath + "/groups/direct/group:engineering",
			stored:     "groups/group:engineering",
			deletePath: mockSchemaPath + "/groups/group:engineering",
		},
		{
			// The conditions are kept on the role they apply to, so the role is what
			// a change outside Terraform deletes, and destroy resets them with a PUT.
			name: "role derivation conditions",
			routes: []mockpermit.Routes{
				mockpermit.Resources, mockpermit.ResourceRoles, mockpermit.ResourceRelations,
				mockpermit.ImplicitGrants, mockpermit.RoleDerivationConditions,
			},
			setup:   noSetup,
			config:  derivedEditorConfig + editorConditionsConfig,
			address: "permitio_role_derivation_conditions.editor",
			// The editor role's own read and the derivation's come first.
			readPath:                 mockSchemaPath + "/resources/file/roles/editor",
			readsBefore:              2,
			stored:                   "resource_roles/file:editor",
			deletePath:               editorConditionsPath,
			deleteMethod:             http.MethodPut,
			createSendsDeleteRequest: true,
		},
		{
			name:       "Elements config",
			routes:     []mockpermit.Routes{mockpermit.Roles, mockpermit.ElementsConfigs},
			setup:      noSetup,
			config:     usersElementsConfig,
			address:    "permitio_elements_config.users",
			readPath:   mockElementsPath + "/config/users",
			stored:     "elements_configs/users",
			deletePath: mockElementsPath + "/users",
		},
		{
			name:       "environment",
			routes:     []mockpermit.Routes{mockpermit.Environments},
			setup:      noSetup,
			config:     stagingEnvironmentConfig,
			address:    "permitio_environment.staging",
			readPath:   mockEnvironmentsPath + "/staging",
			stored:     "environments/" + mockpermit.ProjectKey + ":staging",
			deletePath: mockEnvironmentsPath + "/" + mockpermit.ObjectID(1),
		},
		{
			// Removing a user who is not a member succeeds, as in the API.
			name: "group member",
			routes: []mockpermit.Routes{
				mockpermit.Resources, mockpermit.ResourceRoles, mockpermit.Tenants,
				mockpermit.Groups, mockpermit.Users, mockpermit.GroupMembers,
			},
			setup:      noSetup,
			config:     engineeringGroupConfig + aliceMemberConfig,
			address:    "permitio_group_member.alice",
			readPath:   mockSchemaPath + "/groups/engineering/users",
			stored:     "group_members/group:engineering:alice",
			deletePath: mockSchemaPath + "/groups/engineering/users/alice",
		},
		{
			name: "group nesting",
			routes: []mockpermit.Routes{
				mockpermit.Resources, mockpermit.ResourceRoles, mockpermit.Tenants,
				mockpermit.Groups, mockpermit.GroupNesting,
			},
			setup:    noSetup,
			config:   engineeringGroupConfig + platformNestingConfig,
			address:  "permitio_group_nesting.engineering_platform",
			readPath: mockSchemaPath + "/groups/engineering/children",
			stored:   "group_links/group:engineering:group:platform",
			// What the API answers to undoing a nesting that does not exist is
			// unconfirmed. It answers 404 when the parent is gone, which takes its
			// links with it.
			goneBeforeDestroy: []string{"groups/group:engineering"},
			deletePath:        mockSchemaPath + "/groups/engineering/assign_group",
		},
		{
			name:       "project",
			routes:     []mockpermit.Routes{mockpermit.Projects},
			setup:      noSetup,
			config:     billingProjectConfig,
			address:    "permitio_project.billing",
			readPath:   "/v2/projects/billing",
			stored:     "projects/billing",
			deletePath: "/v2/projects/billing",
		},
		{
			// The mock stores a named API key under its name; the ID is the first
			// the mock gives.
			name:       "API key",
			routes:     []mockpermit.Routes{mockpermit.APIKeys},
			setup:      noSetup,
			config:     ciAPIKeyConfig,
			address:    "permitio_api_key.ci",
			readPath:   mockAPIKeysPath + "/${id}",
			stored:     "api_keys/ci",
			deletePath: mockAPIKeysPath + "/" + mockpermit.ObjectID(1),
		},
		{
			name:       "policy repository",
			routes:     []mockpermit.Routes{mockpermit.PolicyRepos},
			setup:      noSetup,
			config:     policiesRepoConfig,
			address:    "permitio_policy_repo.policies",
			readPath:   mockPolicyReposPath + "/${id}",
			stored:     "policy_repos/" + mockpermit.ProjectKey + ":policies",
			deletePath: mockPolicyReposPath + "/" + mockpermit.ObjectID(1),
		},
		{
			// The API has no delete for an email configuration: destroy drops it from
			// the state only and sends no request, so the object stays in the mock.
			name:                  "email configuration",
			routes:                []mockpermit.Routes{mockpermit.EmailConfigurations},
			setup:                 noSetup,
			config:                smtpEmailConfigurationConfig,
			address:               "permitio_email_configuration.smtp",
			readPath:              mockFactsPath + "/email_configurations",
			stored:                "email_configurations/config",
			deletePath:            mockFactsPath + "/email_configurations",
			destroyMakesNoRequest: true,
		},
	}
}

// smtpEmailConfigurationConfig is the SMTP email configuration of the mock's project
// and environment, named by their IDs so its requests use the ID paths.
const smtpEmailConfigurationConfig = `
resource "permitio_email_configuration" "smtp" {
  project_id          = "` + mockpermit.ProjectID + `"
  environment_id      = "` + mockpermit.EnvironmentID + `"
  email_provider_type = "smtp"
  smtp = {
    host         = "smtp.example.com"
    port         = 587
    username     = "mailer"
    password     = "smtp-pass-fake"
    from_address = "noreply@example.com"
  }
}
`

// ciAPIKeyConfig is an API key of the mock's environment, named by the keys of
// the environment and its project.
const ciAPIKeyConfig = `
resource "permitio_api_key" "ci" {
  name         = "ci"
  object_type  = "env"
  project      = "` + mockpermit.ProjectKey + `"
  environment  = "` + mockpermit.EnvironmentKey + `"
  access_level = "read"
}
`

// usersElementsConfig is a user management Elements config that shows the admin
// role at the first level and has a webhook without a bearer token, which an
// import could not read back.
const usersElementsConfig = `
resource "permitio_role" "admin" {
  key  = "admin"
  name = "Admin"
}

resource "permitio_elements_config" "users" {
  key             = "users"
  name            = "Users"
  elements_type   = "user_management"
  settings        = jsonencode({ configureType = "RBAC" })
  roles_to_levels = { LEVEL_1 = [permitio_role.admin.key] }
  webhook = {
    url = "https://hooks.example.com/users"
  }
}
`

const documentResourceConfig = `
resource "permitio_resource" "document" {
  key     = "document"
  name    = "Document"
  actions = {
    read = { name = "Read" }
  }
}
`

const reviewersUserSetConfig = `
resource "permitio_user_set" "reviewers" {
  key  = "reviewers"
  name = "Reviewers"
  conditions = jsonencode({
    allOf = [{ allOf = [{ "subject.team" = { equals = "review" } }] }]
  })
}
`

const draftsResourceSetConfig = `
resource "permitio_resource_set" "drafts" {
  key      = "drafts"
  name     = "Drafts"
  resource = permitio_resource.document.key
  conditions = jsonencode({
    allOf = [{ allOf = [{ "resource.status" = { equals = "draft" } }] }]
  })
}
`

const folderAndFileConfig = `
resource "permitio_resource" "folder" {
  key     = "folder"
  name    = "Folder"
  actions = {
    list = { name = "List" }
  }
}

resource "permitio_resource" "file" {
  key     = "file"
  name    = "File"
  actions = {
    read = { name = "Read" }
  }
}
`

const parentRelationConfig = `
resource "permitio_relation" "parent" {
  key              = "parent"
  name             = "Parent folder"
  subject_resource = permitio_resource.folder.key
  object_resource  = permitio_resource.file.key
}
`

const acmeTenantConfig = `
resource "permitio_tenant" "acme" {
  key  = "acme"
  name = "Acme"
}
`

// engineeringGroupConfig is the engineering group of acme, of the group resource
// type, which it manages. Permit adds the type's member role.
const engineeringGroupConfig = acmeTenantConfig + `
resource "permitio_resource" "group" {
  key  = "group"
  name = "Group"
  actions = {
    join = { name = "Join" }
  }
}

resource "permitio_group" "engineering" {
  key           = "engineering"
  tenant        = permitio_tenant.acme.key
  resource_type = permitio_resource.group.key
}
`

// aliceMemberConfig is the user alice, a member of the engineering group of
// engineeringGroupConfig.
const aliceMemberConfig = `
resource "permitio_user" "alice" {
  key = "alice"
}

resource "permitio_group_member" "alice" {
  group = permitio_group.engineering.key
  user  = permitio_user.alice.key
}
`

// platformNestingConfig is the platform group of acme, nested in the engineering
// group of engineeringGroupConfig.
const platformNestingConfig = `
resource "permitio_group" "platform" {
  key           = "platform"
  tenant        = permitio_tenant.acme.key
  resource_type = permitio_resource.group.key
}

resource "permitio_group_nesting" "engineering_platform" {
  parent_group = permitio_group.engineering.key
  child_group  = permitio_group.platform.key
}
`

const handbookInstanceConfig = `
resource "permitio_resource_instance" "handbook" {
  key      = "handbook"
  resource = permitio_resource.document.key
  tenant   = permitio_tenant.acme.key
}
`

const ciUserConfig = `
resource "permitio_user" "ci" {
  key   = "ci-bot"
  email = "ci@example.com"
}
`

const editorsActionGroupConfig = `
resource "permitio_resource_action_group" "editors" {
  resource = permitio_resource.document.key
  key      = "editors"
  name     = "Editors"
  actions  = ["read"]
}
`

// reportsHoldsMemoConfig is the reports folder and the memo file of acme, and the
// tuple that says the folder is the memo's parent. It needs folderAndFileConfig,
// parentRelationConfig and acmeTenantConfig.
const reportsHoldsMemoConfig = `
resource "permitio_resource_instance" "reports" {
  key      = "reports"
  resource = permitio_resource.folder.key
  tenant   = permitio_tenant.acme.key
}

resource "permitio_resource_instance" "memo" {
  key      = "memo"
  resource = permitio_resource.file.key
  tenant   = permitio_tenant.acme.key
}

resource "permitio_relationship_tuple" "reports_holds_memo" {
  subject  = "folder:${permitio_resource_instance.reports.key}"
  relation = permitio_relation.parent.key
  object   = "file:${permitio_resource_instance.memo.key}"
}
`

// derivedEditorConfig is folders with a manager role, files with an editor role,
// and the derivation that makes folder managers editors of the files in their
// folders.
const derivedEditorConfig = folderAndFileConfig + parentRelationConfig + `
resource "permitio_role" "manager" {
  key         = "manager"
  name        = "Manager"
  resource    = permitio_resource.folder.key
  permissions = ["list"]
  extends     = []
}

resource "permitio_role" "editor" {
  key         = "editor"
  name        = "Editor"
  resource    = permitio_resource.file.key
  permissions = ["read"]
  extends     = []
}

resource "permitio_role_derivation" "manager_edits_files" {
  resource    = permitio_resource.file.key
  to_role     = permitio_role.editor.key
  on_resource = permitio_resource.folder.key
  role        = permitio_role.manager.key
  linked_by   = permitio_relation.parent.key
}
`

// editorConditionsPath is the path of the conditions of the editor role of
// derivedEditorConfig.
const editorConditionsPath = mockSchemaPath +
	"/resources/file/roles/editor/implicit_grants/conditions"

// editorConditionsConfig is the conditions of the editor role of
// derivedEditorConfig.
const editorConditionsConfig = `
resource "permitio_role_derivation_conditions" "editor" {
  resource                  = permitio_resource.file.key
  role                      = permitio_role.editor.key
  no_direct_roles_on_object = true

  depends_on = [permitio_role_derivation.manager_edits_files]
}
`

const documentReaderRoleConfig = `
resource "permitio_role" "reader" {
  key         = "reader"
  name        = "Reader"
  resource    = permitio_resource.document.key
  permissions = ["read"]
  extends     = []
}
`

// stagingEnvironmentConfig is an environment in the provider's project.
const stagingEnvironmentConfig = `
resource "permitio_environment" "staging" {
  key  = "staging"
  name = "Staging"
}
`

// billingProjectConfig is a project without environments.
const billingProjectConfig = `
resource "permitio_project" "billing" {
  key  = "billing"
  name = "Billing"
}
`

// policiesRepoConfig is a policy repository in the provider's project.
const policiesRepoConfig = `
resource "permitio_policy_repo" "policies" {
  key = "policies"
  url = "git@github.com:acme/policies.git"
  credentials = {
    username    = "git"
    private_key = "-----BEGIN OPENSSH PRIVATE KEY-----"
  }
}
`
