package group_resource_instance_role_assignments_test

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
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
	"github.com/permitio/terraform-provider-permit-io/internal/provider"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/httpclient"
)

var providerFactories = map[string]func() (tfprotov6.ProviderServer, error){
	"permitio": providerserver.NewProtocol6WithError(provider.New("test")()),
}

const (
	developerRolesPath = "/v2/schema/" + mockpermit.ProjectID + "/" + mockpermit.EnvironmentID +
		"/groups/developers/roles"
	editorBody = `{"role": "editor", "resource": "workspace", "resource_instance": "ws-1",
		"tenant": "acme"}`
	viewerBody = `{"role": "viewer", "resource": "workspace", "resource_instance": "ws-1",
		"tenant": "acme"}`
)

// TestGroupResourceInstanceRoleAssignmentCreateImportDestroy runs
// permitio_group_resource_instance_role_assignment through Terraform against the
// mock Permit API and checks the exact bodies the provider sends to assign the role
// to the group and remove it. Every attribute of an assignment forces a replacement,
// so the second step changes the role and checks that the provider removes the old
// one and assigns the new one. The import reads the assignment back as
// group:role:resource:resource_instance:tenant, with the group key as its id. The
// provider sends its group role requests to the project and environment of its API
// key's scope, without listing tenants, which the mock does not serve here, and
// through its own HTTP client, which names the provider in the User-Agent. The
// group is added to the mock, since the provider cannot create one, and is the only
// object left after destroy.
func TestGroupResourceInstanceRoleAssignmentCreateImportDestroy(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Resources, mockpermit.ResourceRoles, mockpermit.Tenants,
		mockpermit.ResourceInstances, mockpermit.GroupRoles)
	m.AddGroup("developers", "acme")
	const address = "permitio_group_resource_instance_role_assignment.developers"

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy: resource.ComposeAggregateTestCheckFunc(
			m.CheckStored("groups/group:developers"),
			m.CheckRequests(http.MethodDelete, developerRolesPath, editorBody, viewerBody),
			checkUserAgent(m, developerRolesPath),
		),
		Steps: []resource.TestStep{
			{
				Config: groupAssignmentConfig("editor"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet(address, "id"),
					resource.TestCheckResourceAttr(address, "group", "developers"),
					resource.TestCheckResourceAttr(address, "role", "editor"),
					resource.TestCheckResourceAttr(address, "resource", "workspace"),
					resource.TestCheckResourceAttr(address, "resource_instance", "ws-1"),
					resource.TestCheckResourceAttr(address, "tenant", "acme"),
					m.CheckRequests(http.MethodPost, developerRolesPath, editorBody),
				),
			},
			{
				Config: groupAssignmentConfig("viewer"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address,
							plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "role", "viewer"),
					m.CheckRequests(http.MethodDelete, developerRolesPath, editorBody),
					m.CheckRequests(http.MethodPost, developerRolesPath, editorBody, viewerBody),
				),
			},
			{
				ResourceName:      address,
				ImportState:       true,
				ImportStateId:     "developers:viewer:workspace:ws-1:acme",
				ImportStateVerify: true,
			},
		},
	})

	m.AssertRoutesHit(mockpermit.GroupRoles)
}

// TestGroupResourceInstanceRoleAssignmentDeleteChecksA404 answers the removal of
// the assignment with 404, as the API may for a tenant that is not the group's,
// which a refresh cannot check. While the group still has the role, the destroy
// fails with an error that names the group's tenant and the import ID with it, and
// the assignment stays in state. Once the role is gone, the same 404 counts as
// removed and the destroy succeeds.
func TestGroupResourceInstanceRoleAssignmentDeleteChecksA404(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Resources, mockpermit.ResourceRoles, mockpermit.Tenants,
		mockpermit.ResourceInstances, mockpermit.GroupRoles)
	m.AddGroup("developers", "acme")
	const address = "permitio_group_resource_instance_role_assignment.developers"
	var stop func()

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy: resource.ComposeAggregateTestCheckFunc(
			m.CheckStored("groups/group:developers"),
			func(*terraform.State) error {
				stop()
				return nil
			},
		),
		Steps: []resource.TestStep{
			{Config: groupAssignmentConfig("editor")},
			{
				PreConfig: func() {
					stop = m.FailRequests(http.MethodDelete, developerRolesPath,
						http.StatusNotFound, 0)
				},
				Config:  groupAssignmentConfig("editor"),
				Destroy: true,
				ExpectError: regexp.MustCompile(wrapped(`but group "developers" still has `+
					`role "editor" on workspace:ws-1. Group "developers" belongs to tenant "acme"`) +
					`(?s).*` + wrapped(`import it as "developers:editor:workspace:ws-1:acme"`)),
			},
			// The destroy removed the viewer role, which the assignment does not
			// depend on, before it failed.
			{
				PreConfig: func() { stop() },
				Config:    groupAssignmentConfig("editor"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address, plancheck.ResourceActionNoop),
					},
				},
			},
			{
				PreConfig: func() {
					m.DeleteStored("group_roles/group:developers:editor:workspace:ws-1:acme")
					stop = m.FailRequests(http.MethodDelete, developerRolesPath,
						http.StatusNotFound, 0)
				},
				Config:  groupAssignmentConfig("editor"),
				Destroy: true,
			},
		},
	})
}

// TestGroupResourceInstanceRoleAssignmentImportChecksTheTenant imports the
// assignment of the developers group, which belongs to acme, with acme's ID, and
// checks that the import stores acme's key. It checks that an import fails with an
// error that names acme when its ID names another tenant or a tenant that does not
// exist, and fails when reading the group or the tenant fails. Permit keeps a
// group's roles in the group's tenant and does not return the tenant of a role, so
// only the import can check it. An import of a group that does not exist finds
// nothing to import. When the API gives the group's tenant by ID, an import by
// acme's key or by acme's ID passes and stores acme's key.
func TestGroupResourceInstanceRoleAssignmentImportChecksTheTenant(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Resources, mockpermit.ResourceRoles, mockpermit.Tenants,
		mockpermit.ResourceInstances, mockpermit.GroupRoles)
	m.AddGroup("developers", "acme")
	const address = "permitio_group_resource_instance_role_assignment.developers"
	config := groupAssignmentConfig("editor") + `
resource "permitio_tenant" "beta" {
  key  = "beta"
  name = "Beta"
}
`
	notGroupTenant := func(tenant string) string {
		return wrapped("Tenant is not the group's tenant") + `(?s).*` +
			wrapped(`names tenant "`+tenant+`", but group "developers" belongs to tenant "acme".`)
	}
	groupPath := "/v2/schema/" + mockpermit.ProjectID + "/" + mockpermit.EnvironmentID +
		"/groups/direct/developers"
	tenantPath := "/v2/facts/" + mockpermit.ProjectID + "/" + mockpermit.EnvironmentID +
		"/tenants/beta"
	var acmeID string
	var stop func()

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckStored("groups/group:developers"),
		Steps: []resource.TestStep{
			{Config: config},
			{
				ResourceName: address,
				ImportState:  true,
				ImportStateIdFunc: func(s *terraform.State) (string, error) {
					acmeID = s.RootModule().Resources["permitio_tenant.acme"].Primary.ID
					if acmeID == "" || acmeID == "acme" {
						return "", fmt.Errorf("acme's id is %q, want its ID", acmeID)
					}
					return "developers:editor:workspace:ws-1:" + acmeID, nil
				},
				ImportStateCheck: func(states []*terraform.InstanceState) error {
					return checkImportedTenant(states, "acme")
				},
			},
			{
				ResourceName:  address,
				ImportState:   true,
				ImportStateId: "developers:editor:workspace:ws-1:beta",
				ExpectError: regexp.MustCompile(notGroupTenant("beta") + `(?s).*` +
					wrapped(`Import the assignment as "developers:editor:workspace:ws-1:acme"`)),
			},
			{
				ResourceName:  address,
				ImportState:   true,
				ImportStateId: "developers:editor:workspace:ws-1:gamma",
				ExpectError:   regexp.MustCompile(notGroupTenant("gamma")),
			},
			{
				ResourceName:  address,
				ImportState:   true,
				ImportStateId: "testers:editor:workspace:ws-1:acme",
				ExpectError:   regexp.MustCompile(wrapped("Cannot import non-existent remote object")),
			},
			{
				PreConfig: func() {
					stop = m.FailRequests(http.MethodGet, groupPath, http.StatusInternalServerError, 0)
				},
				ResourceName:  address,
				ImportState:   true,
				ImportStateId: "developers:editor:workspace:ws-1:acme",
				ExpectError: regexp.MustCompile(
					wrapped(`Unable to read group "developers": 500 Internal Server Error`)),
			},
			{
				PreConfig: func() {
					stop()
					stop = m.FailRequests(http.MethodGet, tenantPath, http.StatusInternalServerError, 0)
				},
				ResourceName:  address,
				ImportState:   true,
				ImportStateId: "developers:editor:workspace:ws-1:beta",
				ExpectError: regexp.MustCompile(
					wrapped(`Unable to read tenant "beta": 500 Internal Server Error`)),
			},
			{
				PreConfig: func() {
					stop()
					m.SetStored("groups/group:developers", map[string]any{"group_tenant": acmeID})
				},
				ResourceName:  address,
				ImportState:   true,
				ImportStateId: "developers:editor:workspace:ws-1:acme",
				ImportStateCheck: func(states []*terraform.InstanceState) error {
					return checkImportedTenant(states, "acme")
				},
			},
			{
				ResourceName: address,
				ImportState:  true,
				ImportStateIdFunc: func(*terraform.State) (string, error) {
					return "developers:editor:workspace:ws-1:" + acmeID, nil
				},
				ImportStateCheck: func(states []*terraform.InstanceState) error {
					return checkImportedTenant(states, "acme")
				},
			},
			{
				PreConfig: func() {
					m.SetStored("groups/group:developers", map[string]any{"group_tenant": "acme"})
				},
				Config: config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address, plancheck.ResourceActionNoop),
					},
				},
			},
		},
	})
}

// TestGroupResourceInstanceRoleAssignmentImportByTenantIDPlansNoChange imports an
// assignment made outside Terraform with the ID of the group's tenant, and checks
// that the next plan of a configuration that names the tenant by key leaves the
// assignment alone. The import stores the tenant's key, and a change of tenant
// would replace the assignment.
func TestGroupResourceInstanceRoleAssignmentImportByTenantIDPlansNoChange(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Resources, mockpermit.ResourceRoles, mockpermit.Tenants,
		mockpermit.ResourceInstances, mockpermit.GroupRoles)
	m.AddGroup("developers", "acme")
	const address = "permitio_group_resource_instance_role_assignment.developers"
	config := groupAssignmentConfig("editor")

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy: resource.ComposeAggregateTestCheckFunc(
			m.CheckStored("groups/group:developers"),
			m.CheckRequests(http.MethodDelete, developerRolesPath, editorBody),
		),
		Steps: []resource.TestStep{
			{
				Config: groupAssignmentObjects,
				Check: func(*terraform.State) error {
					return assignOutsideTerraform(m, editorBody)
				},
			},
			{
				Config:             config,
				ResourceName:       address,
				ImportState:        true,
				ImportStatePersist: true,
				ImportStateIdFunc: func(s *terraform.State) (string, error) {
					acmeID := s.RootModule().Resources["permitio_tenant.acme"].Primary.ID
					if acmeID == "" || acmeID == "acme" {
						return "", fmt.Errorf("acme's id is %q, want its ID", acmeID)
					}
					return "developers:editor:workspace:ws-1:" + acmeID, nil
				},
			},
			{
				Config: config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address, plancheck.ResourceActionNoop),
					},
				},
				Check: resource.TestCheckResourceAttr(address, "tenant", "acme"),
			},
		},
	})
}

// checkImportedTenant returns an error unless states holds one assignment, with
// tenant set to want.
func checkImportedTenant(states []*terraform.InstanceState, want string) error {
	if len(states) != 1 || states[0].Attributes["tenant"] != want {
		return fmt.Errorf("imported %v, want one assignment with tenant %q", states, want)
	}
	return nil
}

// assignOutsideTerraform assigns the role in body to the developers group the way
// a change outside Terraform would, and fails unless the mock answers 200.
func assignOutsideTerraform(m *mockpermit.Server, body string) error {
	request, err := http.NewRequest(http.MethodPost, m.URL+developerRolesPath,
		strings.NewReader(body))
	if err != nil {
		return err
	}
	request.Header.Set("Authorization", "Bearer "+mockpermit.APIKey)
	request.Header.Set("Content-Type", "application/json")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("POST %s: status %s, want 200 OK", developerRolesPath, response.Status)
	}
	return nil
}

// wrapped returns a pattern that matches text in an error that Terraform may have
// wrapped at any of its spaces.
func wrapped(text string) string {
	return strings.ReplaceAll(regexp.QuoteMeta(text), " ", `\s+`)
}

// checkUserAgent returns a check that passes when every POST, GET and DELETE
// request to urlPath, and at least one of each, has the provider's User-Agent.
func checkUserAgent(m *mockpermit.Server, urlPath string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		want := httpclient.UserAgent("test")
		for _, method := range []string{http.MethodPost, http.MethodGet, http.MethodDelete} {
			requests := m.Requests(method, urlPath)
			if len(requests) == 0 {
				return fmt.Errorf("no %s %s request was sent", method, urlPath)
			}
			for _, request := range requests {
				if got := request.Header.Get("User-Agent"); got != want {
					return fmt.Errorf("%s %s: User-Agent = %q, want %q", method, urlPath, got, want)
				}
			}
		}
		return nil
	}
}

// groupAssignmentObjects are a workspace resource with editor and viewer roles, the
// acme tenant and the ws-1 workspace of acme.
const groupAssignmentObjects = `
resource "permitio_resource" "workspace" {
  key         = "workspace"
  name        = "Workspace"
  description = "A shared workspace"
  urn         = "prn:test:workspace"
  actions = {
    read = { name = "Read" }
  }
}

resource "permitio_role" "editor" {
  key         = "editor"
  name        = "Editor"
  description = "Edits a workspace"
  resource    = permitio_resource.workspace.key
  permissions = ["read"]
  extends     = []
}

resource "permitio_role" "viewer" {
  key         = "viewer"
  name        = "Viewer"
  description = "Views a workspace"
  resource    = permitio_resource.workspace.key
  permissions = ["read"]
  extends     = []
}

resource "permitio_tenant" "acme" {
  key         = "acme"
  name        = "Acme"
  description = "The acme tenant"
}

resource "permitio_resource_instance" "ws_1" {
  key      = "ws-1"
  resource = permitio_resource.workspace.key
  tenant   = permitio_tenant.acme.key
}
`

// groupAssignmentConfig returns groupAssignmentObjects and the assignment of role on
// ws-1 to the developers group.
func groupAssignmentConfig(role string) string {
	return groupAssignmentObjects + fmt.Sprintf(`
resource "permitio_group_resource_instance_role_assignment" "developers" {
  group             = "developers"
  role              = permitio_role.%s.key
  resource          = permitio_resource.workspace.key
  resource_instance = permitio_resource_instance.ws_1.key
  tenant            = permitio_tenant.acme.key
}
`, role)
}
