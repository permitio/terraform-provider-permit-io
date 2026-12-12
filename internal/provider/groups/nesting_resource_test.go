package groups_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"regexp"
	"sync/atomic"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
)

const (
	nestingAddress = "permitio_group_nesting.engineering_platform"
	childPath      = groupsPath + "/engineering/assign_group"
	platformBody   = `{"group_instance_key": "platform"}`
)

// nestingRoutes are the route sets of nestingConfig.
var nestingRoutes = []mockpermit.Routes{
	mockpermit.Resources, mockpermit.ResourceRoles, mockpermit.Tenants, mockpermit.Groups,
	mockpermit.GroupNesting,
}

// nestingBase is the engineering and platform groups of acme, of the type group.
var nestingBase = typeConfig("group") + `
resource "permitio_group" "engineering" {
  key           = "engineering"
  tenant        = permitio_tenant.acme.key
  resource_type = permitio_resource.group.key
}

resource "permitio_group" "platform" {
  key           = "platform"
  tenant        = permitio_tenant.acme.key
  resource_type = permitio_resource.group.key
}
`

// nestingConfig nests platform in engineering.
var nestingConfig = nestingBase + `
resource "permitio_group_nesting" "engineering_platform" {
  parent_group = permitio_group.engineering.key
  child_group  = permitio_group.platform.key
}
`

// TestGroupNestingCreateImportDestroy nests a group in another, checks the request
// that does it, imports the nesting, and checks that destroy undoes it.
func TestGroupNestingCreateImportDestroy(t *testing.T) {
	m := mockpermit.New(t, nestingRoutes...)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: nestingConfig,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(nestingAddress, "id", "engineering:platform"),
					resource.TestCheckResourceAttr(nestingAddress, "parent_group", "engineering"),
					resource.TestCheckResourceAttr(nestingAddress, "child_group", "platform"),
					m.CheckRequests(http.MethodPut, childPath, platformBody),
				),
			},
			{
				Config: nestingConfig,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
			{
				ResourceName:      nestingAddress,
				ImportState:       true,
				ImportStateId:     "engineering:platform",
				ImportStateVerify: true,
			},
			{
				ResourceName:  nestingAddress,
				ImportState:   true,
				ImportStateId: "engineering",
				ExpectError: regexp.MustCompile(`Expected an import ID in the format\s+` +
					`"parent_group:child_group",\s+got\s+"engineering"`),
			},
		},
	})

	m.AssertRoutesHit(mockpermit.GroupNesting)
	if err := m.CheckRequests(http.MethodDelete, childPath, platformBody)(nil); err != nil {
		t.Error(err)
	}
}

// TestGroupNestingAlreadyInPermit adds a second resource for a nesting that exists,
// and checks that its create finds the nesting among the parent's children and
// fails with the import command without sending the request that nests.
func TestGroupNestingAlreadyInPermit(t *testing.T) {
	m := mockpermit.New(t, nestingRoutes...)
	duplicate := nestingConfig + `
resource "permitio_group_nesting" "again" {
  parent_group = permitio_group_nesting.engineering_platform.parent_group
  child_group  = permitio_group_nesting.engineering_platform.child_group
}
`

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{Config: nestingConfig},
			{
				Config: duplicate,
				ExpectError: regexp.MustCompile(`Group nesting already exists(?s:.*)Group\s+` +
					`"platform"\s+is\s+already\s+a\s+child\s+of\s+group\s+"engineering"(?s:.*)` +
					`terraform\s+import\s+permitio_group_nesting.<name>\s+` +
					`"engineering:platform"`),
				Check: checkRequestCount(m, http.MethodPut, childPath, 1),
			},
			{
				Config: nestingConfig,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
		},
	})
}

// TestGroupNestingCreateRetriedAfterTheAPIAppliedIt applies the first request that
// nests and answers it with 504, so that the provider's client sends it again and
// gets the API's 409 for a nesting that exists, and checks that the create counts
// the 409 as done.
func TestGroupNestingCreateRetriedAfterTheAPIAppliedIt(t *testing.T) {
	m := mockpermit.New(t, nestingRoutes...)
	target, err := url.Parse(m.URL)
	if err != nil {
		t.Fatalf("parsing the mock's URL: %v", err)
	}
	toMock := httputil.NewSingleHostReverseProxy(target)
	var applied atomic.Bool
	interceptRequests(t, m, func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method != http.MethodPut || r.URL.Path != childPath || applied.Load() {
			return false
		}
		applied.Store(true)
		toMock.ServeHTTP(httptest.NewRecorder(), r)
		w.Header().Set("Retry-After", "0")
		w.WriteHeader(http.StatusGatewayTimeout)
		return true
	})

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: nestingConfig,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(nestingAddress, "id", "engineering:platform"),
					checkRequestCount(m, http.MethodPut, childPath, 2),
				),
			},
			{
				Config: nestingConfig,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
		},
	})
}

// TestGroupNestingCreateErrorWithoutConflict fails the create with another status,
// and checks that the error does not suggest an import.
func TestGroupNestingCreateErrorWithoutConflict(t *testing.T) {
	m := mockpermit.New(t, nestingRoutes...)
	stop := m.FailRequests(http.MethodPut, childPath, http.StatusInternalServerError, 0)
	t.Cleanup(stop)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: nestingConfig,
				ExpectError: regexp.MustCompile(`Unable to create group nesting ` +
					`"engineering:platform": 500\s+Internal\s+Server\s+Error:\s+object\s+not\s+` +
					`found\s*$`),
			},
		},
	})
}

// TestGroupNestingChildOfAnotherType makes the child the API lists a group of
// another resource type with the child's key, and checks that a refresh drops the
// nesting, and that an import finds it once the child is of the type group again.
// The configuration does not manage the groups, whose refresh would fail on the
// type.
func TestGroupNestingChildOfAnotherType(t *testing.T) {
	m := mockpermit.New(t, nestingRoutes...)
	m.AddGroup("engineering", "acme")
	m.AddGroup("platform", "acme")
	const config = `
resource "permitio_group_nesting" "engineering_platform" {
  parent_group = "engineering"
  child_group  = "platform"
}
`

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckStored("groups/group:engineering", "groups/group:platform"),
		Steps: []resource.TestStep{
			{Config: config},
			{
				PreConfig: func() {
					m.SetStored("groups/group:platform",
						map[string]any{"group_resource_type_key": "team"})
				},
				RefreshState:       true,
				ExpectNonEmptyPlan: true,
				Check: func(s *terraform.State) error {
					if _, ok := s.RootModule().Resources[nestingAddress]; ok {
						return fmt.Errorf("%s is still in the state", nestingAddress)
					}
					return nil
				},
			},
			{
				PreConfig: func() {
					m.SetStored("groups/group:platform",
						map[string]any{"group_resource_type_key": "group"})
				},
				Config:             config,
				ResourceName:       nestingAddress,
				ImportState:        true,
				ImportStateId:      "engineering:platform",
				ImportStatePersist: true,
			},
		},
	})
}

// TestGroupNestingRemovedOutsideTerraform undoes the nesting outside Terraform, and
// checks that the next plan nests the group again.
func TestGroupNestingRemovedOutsideTerraform(t *testing.T) {
	m := mockpermit.New(t, nestingRoutes...)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{Config: nestingConfig},
			{
				PreConfig: func() {
					m.DeleteStored("group_links/group:engineering:group:platform")
				},
				Config: nestingConfig,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(nestingAddress,
							plancheck.ResourceActionCreate),
					},
				},
				Check: checkRequestCount(m, http.MethodPut, childPath, 2),
			},
		},
	})
}

// TestGroupNestingGoneBeforeTheDelete undoes the nesting outside Terraform between
// the refresh and the request that undoes it, which the server answers with 422,
// and checks that the destroy takes the nesting the parent no longer lists as
// done.
func TestGroupNestingGoneBeforeTheDelete(t *testing.T) {
	m := mockpermit.New(t, nestingRoutes...)
	interceptRequests(t, m, func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method != http.MethodDelete || r.URL.Path != childPath {
			return false
		}
		m.DeleteStored("group_links/group:engineering:group:platform")
		w.WriteHeader(http.StatusUnprocessableEntity)
		return true
	})

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{Config: nestingConfig},
			{Config: nestingBase},
		},
	})
}

// TestGroupNestingDeleteFailsWhenTheListFails answers the request that undoes the
// nesting and the list of the parent's children that follows it with 500, and
// checks that the destroy fails with the errors of both requests.
func TestGroupNestingDeleteFailsWhenTheListFails(t *testing.T) {
	m := mockpermit.New(t, nestingRoutes...)
	var failing, deleteFailed atomic.Bool
	interceptRequests(t, m, func(w http.ResponseWriter, r *http.Request) bool {
		if !failing.Load() {
			return false
		}
		switch {
		case r.Method == http.MethodDelete && r.URL.Path == childPath:
			deleteFailed.Store(true)
		case r.Method == http.MethodGet && r.URL.Path == groupsPath+"/engineering/children" &&
			deleteFailed.Load():
		default:
			return false
		}
		w.WriteHeader(http.StatusInternalServerError)
		return true
	})

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{Config: nestingConfig},
			{
				PreConfig: func() { failing.Store(true) },
				Config:    nestingBase,
				ExpectError: regexp.MustCompile(`Unable to delete group nesting(?s:.*)Unable ` +
					`to delete group nesting "engineering:platform": 500\s+Internal\s+Server\s+` +
					`Error(?s:.*)Listing\s+the\s+children\s+of\s+the\s+parent\s+group\s+to\s+` +
					`check\s+whether\s+the\s+nesting\s+is\s+gone\s+also\s+failed:\s+list\s+` +
					`children\s+of\s+group\s+"engineering":(?s:.*)500`),
			},
			{
				PreConfig: func() {
					failing.Store(false)
					deleteFailed.Store(false)
				},
				Config: nestingBase,
			},
		},
	})
}

// interceptRequests points the provider at a server that answers a request with
// intercept when intercept returns true, and passes every other request on to m.
func interceptRequests(t *testing.T, m *mockpermit.Server,
	intercept func(w http.ResponseWriter, r *http.Request) bool,
) {
	t.Helper()
	target, err := url.Parse(m.URL)
	if err != nil {
		t.Fatalf("parsing the mock's URL: %v", err)
	}
	proxy := httputil.NewSingleHostReverseProxy(target)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !intercept(w, r) {
			proxy.ServeHTTP(w, r)
		}
	}))
	t.Cleanup(server.Close)
	t.Setenv("PERMITIO_API_URL", server.URL)
}
