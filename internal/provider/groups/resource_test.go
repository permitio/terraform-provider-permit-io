package groups_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
	"github.com/permitio/terraform-provider-permit-io/internal/provider"
)

var providerFactories = map[string]func() (tfprotov6.ProviderServer, error){
	"permitio": providerserver.NewProtocol6WithError(provider.New("test")()),
}

const (
	schemaPath  = "/v2/schema/" + mockpermit.ProjectID + "/" + mockpermit.EnvironmentID
	tenantsPath = "/v2/facts/" + mockpermit.ProjectID + "/" + mockpermit.EnvironmentID +
		"/tenants"
	groupsPath = schemaPath + "/groups"
	address    = "permitio_group.engineering"
)

// typeConfig returns the resource type with key typeKey and the acme tenant.
// Permit adds the type's member role with the first group of the type.
func typeConfig(typeKey string) string {
	return fmt.Sprintf(`
resource "permitio_resource" "%[1]s" {
  key  = %[1]q
  name = %[1]q
  actions = {
    join = { name = "Join" }
  }
}

resource "permitio_tenant" "acme" {
  key  = "acme"
  name = "Acme"
}
`, typeKey)
}

// groupConfig is the engineering group of acme, of the default resource type, with
// what it needs. It names no resource type, so it depends on the type.
var groupConfig = typeConfig("group") + `
resource "permitio_group" "engineering" {
  key    = "engineering"
  tenant = permitio_tenant.acme.key

  depends_on = [permitio_resource.group]
}
`

// teamGroupConfig is the engineering group of acme, of the resource type team.
var teamGroupConfig = typeConfig("team") + `
resource "permitio_group" "engineering" {
  key           = "engineering"
  tenant        = permitio_tenant.acme.key
  resource_type = permitio_resource.team.key
}
`

const (
	engineeringRead   = groupsPath + "/direct/group:engineering"
	engineeringDelete = groupsPath + "/group:engineering"
)

// routes are the route sets of groupConfig.
var routes = []mockpermit.Routes{
	mockpermit.Resources, mockpermit.ResourceRoles, mockpermit.Tenants, mockpermit.Groups,
}

// TestGroupCreateImportDestroy creates a group of the default resource type,
// checks the body that creates it and that the ID comes from the read that
// follows, which names the group by its type and key, imports it by its key and by
// its type and key, and destroys it by its type and key.
func TestGroupCreateImportDestroy(t *testing.T) {
	m := mockpermit.New(t, routes...)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: groupConfig,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "id", mockpermit.ObjectID(5)),
					resource.TestCheckResourceAttr(address, "key", "engineering"),
					resource.TestCheckResourceAttr(address, "tenant", "acme"),
					resource.TestCheckResourceAttr(address, "resource_type", "group"),
					m.CheckRequests(http.MethodPost, groupsPath, `{
						"group_instance_key": "engineering", "group_tenant": "acme",
						"group_resource_type_key": "group"
					}`),
					checkRequestCount(m, http.MethodGet, engineeringRead, 1),
				),
			},
			{
				ResourceName:      address,
				ImportState:       true,
				ImportStateId:     "engineering",
				ImportStateVerify: true,
			},
			{
				ResourceName:      address,
				ImportState:       true,
				ImportStateId:     "group:engineering",
				ImportStateVerify: true,
			},
		},
	})

	m.AssertRoutesHit(mockpermit.Groups)
	if got := len(m.Requests(http.MethodDelete, engineeringDelete)); got != 1 {
		t.Errorf("destroy sent %d deletes of the group, want 1", got)
	}
}

// TestGroupOfAnotherResourceType creates a group of a resource type the
// configuration manages, imports it by its type and key, and checks that an import
// by its key alone, which names a group of the type group, finds no group.
func TestGroupOfAnotherResourceType(t *testing.T) {
	m := mockpermit.New(t, routes...)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: teamGroupConfig,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "resource_type", "team"),
					m.CheckRequests(http.MethodPost, groupsPath, `{
						"group_instance_key": "engineering", "group_tenant": "acme",
						"group_resource_type_key": "team"
					}`),
					checkRequestCount(m, http.MethodGet,
						groupsPath+"/direct/team:engineering", 1),
				),
			},
			{
				ResourceName:      address,
				ImportState:       true,
				ImportStateId:     "team:engineering",
				ImportStateVerify: true,
			},
			{
				ResourceName:  address,
				ImportState:   true,
				ImportStateId: "team:",
				ExpectError: regexp.MustCompile(`Expected an import ID in the format "key" ` +
					`or\s+"resource_type:key",\s+got\s+"team:"`),
			},
			{
				ResourceName:  address,
				ImportState:   true,
				ImportStateId: "engineering",
				ExpectError:   regexp.MustCompile(`Cannot import non-existent remote object`),
			},
		},
	})

	if got := len(m.Requests(http.MethodDelete, groupsPath+"/team:engineering")); got != 1 {
		t.Errorf("destroy sent %d deletes of the group, want 1", got)
	}
}

// TestGroupsOfTwoTypesShareAKey manages a group of the type group and one of the
// type team with the same key, and checks that each is read and deleted by its own
// type and key, so that a refresh plans nothing and destroy deletes both.
func TestGroupsOfTwoTypesShareAKey(t *testing.T) {
	m := mockpermit.New(t, routes...)
	config := groupConfig + `
resource "permitio_resource" "team" {
  key  = "team"
  name = "team"
  actions = {
    join = { name = "Join" }
  }
}

resource "permitio_group" "team_engineering" {
  key           = "engineering"
  tenant        = permitio_tenant.acme.key
  resource_type = permitio_resource.team.key
}
`

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: config,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "resource_type", "group"),
					resource.TestCheckResourceAttr("permitio_group.team_engineering",
						"resource_type", "team"),
					resource.TestCheckResourceAttrPair(address, "key",
						"permitio_group.team_engineering", "key"),
				),
			},
			{
				Config: config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
		},
	})

	for _, path := range []string{engineeringDelete, groupsPath + "/team:engineering"} {
		if got := len(m.Requests(http.MethodDelete, path)); got != 1 {
			t.Errorf("DELETE %s: got %d requests, want 1", path, got)
		}
	}
}

// TestGroupOfAnotherTypeFailsTheRefresh makes the API answer the read of the group
// with a group of another resource type, and checks that the refresh fails with
// the ID to import it with and keeps the group in the state.
func TestGroupOfAnotherTypeFailsTheRefresh(t *testing.T) {
	m := mockpermit.New(t, routes...)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{Config: groupConfig},
			{
				PreConfig: func() {
					m.SetStored("groups/group:engineering",
						map[string]any{"group_resource_type_key": "team"})
				},
				RefreshState: true,
				ExpectError: regexp.MustCompile(`Unexpected group resource type(?s:.*)` +
					`group\s+"engineering"\s+of\s+the\s+resource\s+type\s+"group"\s+with\s+a\s+` +
					`group\s+of\s+the\s+resource\s+type\s+"team"(?s:.*)import\s+the\s+group\s+` +
					`as\s+"team:engineering"`),
			},
			{
				PreConfig: func() {
					m.SetStored("groups/group:engineering",
						map[string]any{"group_resource_type_key": "group"})
				},
				Config: groupConfig,
				Check:  resource.TestCheckResourceAttrSet(address, "id"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
		},
	})
}

// TestGroupCreateGetsAnotherType answers the read that follows the create with a
// group of another resource type, and checks that the apply fails with the ID to
// import the group with, and leaves it out of the state.
func TestGroupCreateGetsAnotherType(t *testing.T) {
	m := mockpermit.New(t, routes...)
	target, err := url.Parse(m.URL)
	if err != nil {
		t.Fatalf("parsing the mock's URL: %v", err)
	}
	proxy := httputil.NewSingleHostReverseProxy(target)
	proxy.ModifyResponse = func(answer *http.Response) error {
		if answer.Request.Method != http.MethodGet || answer.Request.URL.Path != engineeringRead {
			return nil
		}
		return setTeamType(answer)
	}
	server := httptest.NewServer(proxy)
	t.Cleanup(server.Close)
	t.Setenv("PERMITIO_API_URL", server.URL)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckStored("groups/group:engineering"),
		Steps: []resource.TestStep{
			{
				Config: groupConfig,
				ExpectError: regexp.MustCompile(`Unexpected group resource type(?s:.*)` +
					`resource\s+type\s+"team"(?s:.*)import\s+the\s+group\s+as\s+` +
					`"team:engineering"(?s:.*)Permit\s+created\s+the\s+group`),
			},
		},
	})
}

// setTeamType sets the resource type of the group in answer to team.
func setTeamType(answer *http.Response) error {
	var group map[string]any
	if err := json.NewDecoder(answer.Body).Decode(&group); err != nil {
		return err
	}
	if err := answer.Body.Close(); err != nil {
		return err
	}
	group["group_resource_type_key"] = "team"
	body, err := json.Marshal(group)
	if err != nil {
		return err
	}
	answer.Body = io.NopCloser(bytes.NewReader(body))
	answer.ContentLength = int64(len(body))
	answer.Header.Set("Content-Length", strconv.Itoa(len(body)))
	return nil
}

// TestGroupDestroyDeletesManagedMemberRole manages the member role of the type
// team with a permitio_role, removes the only group of the type from the
// configuration, and checks that destroying the group deletes the role in Permit,
// so that the next plan creates it again.
func TestGroupDestroyDeletesManagedMemberRole(t *testing.T) {
	m := mockpermit.New(t, routes...)
	withoutGroup := typeConfig("team") + `
resource "permitio_role" "member" {
  key         = "member"
  name        = "Member"
  resource    = permitio_resource.team.key
  permissions = ["join"]
}
`
	withGroup := withoutGroup + `
resource "permitio_group" "engineering" {
  key           = "engineering"
  tenant        = permitio_tenant.acme.key
  resource_type = permitio_resource.team.key

  depends_on = [permitio_role.member]
}
`

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: withGroup,
				Check:  checkStoredRole(m, true),
			},
			{
				Config:             withoutGroup,
				ExpectNonEmptyPlan: true,
				Check:              checkStoredRole(m, false),
			},
			{
				Config: withoutGroup,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction("permitio_role.member",
							plancheck.ResourceActionCreate),
					},
				},
				Check: checkStoredRole(m, true),
			},
		},
	})
}

// checkStoredRole checks that the mock holds the member role of the type team when
// want is true, and that it does not when want is false.
func checkStoredRole(m *mockpermit.Server, want bool) resource.TestCheckFunc {
	return func(*terraform.State) error {
		if got := slices.Contains(m.StoredKeys(), "resource_roles/team:member"); got != want {
			return fmt.Errorf("the member role of team is stored = %v, want %v", got, want)
		}
		return nil
	}
}

// TestGroupTenantGivenByID makes the mock give the group's tenant by its ID, and
// checks that a refresh keeps the tenant's key, with no change planned, and that an
// import stores the key. When the tenant is not found, the refresh stores the
// tenant as the API gives it, and the next plan replaces the group.
func TestGroupTenantGivenByID(t *testing.T) {
	m := mockpermit.New(t, routes...)
	var acmeID string

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: groupConfig,
				Check: func(s *terraform.State) error {
					acmeID = s.RootModule().Resources["permitio_tenant.acme"].Primary.ID
					return nil
				},
			},
			{
				PreConfig: func() {
					m.SetStored("groups/group:engineering", map[string]any{"group_tenant": acmeID})
				},
				Config: groupConfig,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "tenant", "acme"),
					func(*terraform.State) error {
						return checkRequestCount(m, http.MethodGet,
							tenantsPath+"/"+acmeID, 1)(nil)
					},
				),
			},
			{
				ResourceName:      address,
				ImportState:       true,
				ImportStateId:     "engineering",
				ImportStateVerify: true,
			},
			{
				PreConfig: func() {
					m.SetStored("groups/group:engineering", map[string]any{"group_tenant": "globex"})
				},
				RefreshState:       true,
				ExpectNonEmptyPlan: true,
				Check:              resource.TestCheckResourceAttr(address, "tenant", "globex"),
			},
		},
	})
}

// TestGroupTenantReadFails fails the read of the tenant that the API gives by ID,
// and checks that the refresh fails with an error that names the tenant and the
// group, and keeps the group.
func TestGroupTenantReadFails(t *testing.T) {
	m := mockpermit.New(t, routes...)
	var acmeID string
	var stop func()

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: groupConfig,
				Check: func(s *terraform.State) error {
					acmeID = s.RootModule().Resources["permitio_tenant.acme"].Primary.ID
					return nil
				},
			},
			{
				PreConfig: func() {
					m.SetStored("groups/group:engineering", map[string]any{"group_tenant": acmeID})
					stop = m.FailRequests(http.MethodGet, tenantsPath+"/"+acmeID,
						http.StatusInternalServerError, 0)
				},
				RefreshState: true,
				ExpectError: regexp.MustCompile(`Unable to read group(?s:.*)Unable to read ` +
					`tenant(?s:.*)500\s+Internal\s+Server\s+Error(?s:.*)tenant\s+of\s+group\s+` +
					`"engineering"`),
			},
			{
				PreConfig: func() { stop() },
				Config:    groupConfig,
				PlanOnly:  true,
			},
		},
	})
}

// TestGroupAlreadyInPermit adds a second resource for a group that exists, of the
// default type and of another, and checks that the API's 409, to the create and to
// the create sent again, fails the create with the import command and the group's
// import ID.
func TestGroupAlreadyInPermit(t *testing.T) {
	tests := []struct {
		name, config, typeKey, importID string
	}{
		{name: "type group", config: groupConfig, typeKey: "group", importID: "engineering"},
		{name: "another type", config: teamGroupConfig, typeKey: "team",
			importID: "team:engineering"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := mockpermit.New(t, routes...)
			duplicate := tt.config + fmt.Sprintf(`
resource "permitio_group" "again" {
  key           = permitio_group.engineering.key
  tenant        = permitio_group.engineering.tenant
  resource_type = %q
}
`, tt.typeKey)

			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: providerFactories,
				CheckDestroy:             m.CheckEmpty,
				Steps: []resource.TestStep{
					{
						Config: duplicate,
						ExpectError: regexp.MustCompile(`Unable to create group "engineering": ` +
							`409 Conflict(?s:.*)Permit\s+may\s+already\s+hold\s+a\s+group(?s:.*)` +
							`terraform\s+import\s+permitio_group.<name>\s+"` +
							regexp.QuoteMeta(tt.importID) + `"`),
					},
				},
			})

			if got := len(m.Requests(http.MethodPost, groupsPath)); got != 3 {
				t.Errorf("sent %d group creates, want 3: one for engineering and two "+
					"for the duplicate, whose 409 is sent again", got)
			}
		})
	}
}

// memberRoleConflict is the API's answer to the create of a group that loses the
// race to add the member role of the group's resource type to another create: 409,
// and nothing changed.
const memberRoleConflict = `{"error_code": "DUPLICATE_ENTITY", "message": "This key: ` +
	`'member' already in use, You have tried to create an object of type role that ` +
	`exists - key='member'. Your data was not changed."}`

// TestGroupCreateSentAgainAfterAConflict answers the first create of each group
// with the API's 409 of a create that lost the race to add the member role, as
// the API answers one of two creates of groups of a type without the role sent at
// once, and checks that the provider sends the create again and creates both
// groups. It also checks that the provider does not send again a create that
// answers another error.
func TestGroupCreateSentAgainAfterAConflict(t *testing.T) {
	m := mockpermit.New(t, routes...)
	target, err := url.Parse(m.URL)
	if err != nil {
		t.Fatalf("parsing the mock's URL: %v", err)
	}
	conflicted := map[string]bool{}
	var mu sync.Mutex
	mock := httputil.NewSingleHostReverseProxy(target)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == groupsPath {
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Errorf("reading a group create: %v", err)
			}
			r.Body = io.NopCloser(bytes.NewReader(body))
			mu.Lock()
			first := !conflicted[string(body)]
			conflicted[string(body)] = true
			mu.Unlock()
			if first {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusConflict)
				_, _ = io.WriteString(w, memberRoleConflict)
				return
			}
		}
		mock.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	t.Setenv("PERMITIO_API_URL", server.URL)
	twoGroups := groupConfig + `
resource "permitio_group" "platform" {
  key    = "platform"
  tenant = permitio_tenant.acme.key

  depends_on = [permitio_resource.group]
}
`

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: twoGroups,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet(address, "id"),
					resource.TestCheckResourceAttrSet("permitio_group.platform", "id"),
					checkRequestCount(m, http.MethodPost, groupsPath, 2),
					func(*terraform.State) error {
						mu.Lock()
						defer mu.Unlock()
						if len(conflicted) != 2 {
							return fmt.Errorf("answered %d creates with 409, want 2",
								len(conflicted))
						}
						return nil
					},
				),
			},
		},
	})

	t.Setenv("PERMITIO_API_URL", m.URL)
	stop := m.FailRequests(http.MethodPost, groupsPath, http.StatusInternalServerError, 0)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: groupConfig,
				ExpectError: regexp.MustCompile(
					`Unable to create group "engineering": 500 Internal Server Error`),
			},
		},
	})
	stop()
	if got := len(m.Requests(http.MethodPost, groupsPath)); got != 3 {
		t.Errorf("the create that answered 500 was sent %d times, want 1", got-2)
	}
}

// TestGroupCreateFailsWhenTheReadFails fails the read that follows the create, and
// checks that the apply fails and keeps the group, which Permit holds, in the state
// as tainted, so that the next apply replaces it and leaves one group in Permit.
func TestGroupCreateFailsWhenTheReadFails(t *testing.T) {
	tests := []struct {
		name, config, ident string
	}{
		{name: "type group", config: groupConfig, ident: "group:engineering"},
		{name: "another type", config: teamGroupConfig, ident: "team:engineering"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := mockpermit.New(t, routes...)
			stop := m.FailRequests(http.MethodGet, groupsPath+"/direct/"+tt.ident,
				http.StatusInternalServerError, 0)

			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: providerFactories,
				CheckDestroy:             m.CheckEmpty,
				Steps: []resource.TestStep{
					{
						Config: tt.config,
						ExpectError: regexp.MustCompile(`Unable to read group "engineering": ` +
							`500(?s:.*)Permit created the group, but reading its ID ` +
							`failed\.(?s:.*)tainted`),
					},
					{
						PreConfig: func() { stop() },
						Config:    tt.config,
						ConfigPlanChecks: resource.ConfigPlanChecks{
							PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(
								address, plancheck.ResourceActionDestroyBeforeCreate)},
						},
						Check: resource.ComposeAggregateTestCheckFunc(
							resource.TestCheckResourceAttrSet(address, "id"),
							checkRequestCount(m, http.MethodPost, groupsPath, 2),
							checkRequestCount(m, http.MethodDelete, groupsPath+"/"+tt.ident, 1),
						),
					},
					{
						Config: tt.config,
						ConfigPlanChecks: resource.ConfigPlanChecks{
							PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
						},
					},
				},
			})
		})
	}
}

// checkRequestCount fails unless the mock has received want requests with this
// method and path.
func checkRequestCount(m *mockpermit.Server, method, path string,
	want int,
) resource.TestCheckFunc {
	return func(*terraform.State) error {
		if got := len(m.Requests(method, path)); got != want {
			return fmt.Errorf("%s %s: got %d requests, want %d", method, path, got, want)
		}
		return nil
	}
}
