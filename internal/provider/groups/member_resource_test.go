package groups_test

import (
	"fmt"
	"net/http"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
)

const (
	memberAddress   = "permitio_group_member.alice"
	aliceMemberPath = groupsPath + "/engineering/users/alice"
	engineeringList = groupsPath + "/engineering/users"
)

// memberRoutes are the route sets of memberConfig.
var memberRoutes = []mockpermit.Routes{
	mockpermit.Resources, mockpermit.ResourceRoles, mockpermit.Tenants, mockpermit.Groups,
	mockpermit.Users, mockpermit.GroupMembers,
}

// membersBase is the engineering group of acme, of the type group, and the user
// alice.
var membersBase = typeConfig("group") + `
resource "permitio_group" "engineering" {
  key           = "engineering"
  tenant        = permitio_tenant.acme.key
  resource_type = permitio_resource.group.key
}

resource "permitio_user" "alice" {
  key = "alice"
}
`

// memberConfig makes alice a member of engineering.
var memberConfig = membersBase + `
resource "permitio_group_member" "alice" {
  group = permitio_group.engineering.key
  user  = permitio_user.alice.key
}
`

// TestGroupMemberCreateImportDestroy makes a user a member of a group, checks that
// the create reads the group and sends its tenant, imports the membership, and
// checks that destroy removes it with the group's tenant.
func TestGroupMemberCreateImportDestroy(t *testing.T) {
	m := mockpermit.New(t, memberRoutes...)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: memberConfig,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(memberAddress, "id", "engineering:alice"),
					resource.TestCheckResourceAttr(memberAddress, "group", "engineering"),
					resource.TestCheckResourceAttr(memberAddress, "user", "alice"),
					m.CheckRequests(http.MethodPut, aliceMemberPath, `{"tenant": "acme"}`),
					checkRequestCount(m, http.MethodGet, engineeringRead, 2),
				),
			},
			{
				Config: memberConfig,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
			{
				ResourceName:      memberAddress,
				ImportState:       true,
				ImportStateId:     "engineering:alice",
				ImportStateVerify: true,
			},
			{
				ResourceName:  memberAddress,
				ImportState:   true,
				ImportStateId: "engineering:",
				ExpectError: regexp.MustCompile(`Expected an import ID in the format\s+` +
					`"group:user",\s+got\s+"engineering:"`),
			},
		},
	})

	m.AssertRoutesHit(mockpermit.GroupMembers)
	if err := m.CheckRequests(http.MethodDelete, aliceMemberPath,
		`{"tenant": "acme"}`)(nil); err != nil {
		t.Error(err)
	}
}

// TestGroupMemberByUserID names the user by ID, and checks that the membership is
// found among the group's users by the user's ID, so that a refresh plans nothing.
func TestGroupMemberByUserID(t *testing.T) {
	m := mockpermit.New(t, memberRoutes...)
	config := membersBase + `
resource "permitio_group_member" "alice" {
  group = permitio_group.engineering.key
  user  = permitio_user.alice.id
}
`

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: config,
				Check: resource.TestCheckResourceAttrPair(memberAddress, "user",
					"permitio_user.alice", "id"),
			},
			{
				Config: config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
		},
	})
}

// TestGroupMemberAlreadyInPermit adds a second resource for a membership that
// exists, and checks that its create fails with the import command, sends no
// request that adds the user, and leaves the first resource's membership.
func TestGroupMemberAlreadyInPermit(t *testing.T) {
	m := mockpermit.New(t, memberRoutes...)
	duplicate := memberConfig + `
resource "permitio_group_member" "again" {
  group = permitio_group_member.alice.group
  user  = permitio_group_member.alice.user
}
`

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{Config: memberConfig},
			{
				Config: duplicate,
				ExpectError: regexp.MustCompile(`Group member already exists(?s:.*)User\s+` +
					`"alice"\s+is\s+already\s+a\s+member\s+of\s+group\s+"engineering"(?s:.*)` +
					`terraform\s+import\s+permitio_group_member.<name>\s+"engineering:alice"`),
				Check: checkRequestCount(m, http.MethodPut, aliceMemberPath, 1),
			},
			{
				Config: memberConfig,
				Check: resource.ComposeAggregateTestCheckFunc(
					checkRequestCount(m, http.MethodPut, aliceMemberPath, 1),
					m.CheckStored("group_members/group:engineering:alice",
						"groups/group:engineering", "resource_roles/group:member",
						"resources/group", "tenants/acme", "users/alice"),
				),
			},
		},
	})
}

// TestGroupMemberGoneWithItsGroup deletes the group outside Terraform, and checks
// that the refresh drops the membership, which the next apply adds again to the
// new group, and that destroy, after the group is gone again, takes the group's
// absence as the membership's removal.
func TestGroupMemberGoneWithItsGroup(t *testing.T) {
	m := mockpermit.New(t, memberRoutes...)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy: resource.ComposeAggregateTestCheckFunc(
			m.CheckEmpty,
			checkRequestCount(m, http.MethodDelete, aliceMemberPath, 0),
		),
		Steps: []resource.TestStep{
			{Config: memberConfig},
			{
				PreConfig: func() { m.DeleteStored("groups/group:engineering") },
				Config:    memberConfig,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction("permitio_group.engineering",
							plancheck.ResourceActionCreate),
						plancheck.ExpectResourceAction(memberAddress,
							plancheck.ResourceActionCreate),
					},
				},
				Check: checkRequestCount(m, http.MethodPut, aliceMemberPath, 2),
			},
			{
				PreConfig: func() { m.DeleteStored("groups/group:engineering") },
				Config:    memberConfig,
				Destroy:   true,
			},
		},
	})
}

// TestGroupMemberGroupReadFails fails the read of the group that the create and
// the destroy of a membership send to find the group's tenant, and checks that
// each fails with an error that names the group and the user, and changes
// nothing. The configuration does not manage the group, which would read it too.
func TestGroupMemberGroupReadFails(t *testing.T) {
	m := mockpermit.New(t, memberRoutes...)
	m.AddGroup("engineering", "acme")
	m.AddUser(`{"key": "alice"}`)
	const config = `
resource "permitio_group_member" "alice" {
  group = "engineering"
  user  = "alice"
}
`
	stop := func() {}
	readError := `Unable to read group "engineering": 500\s+Internal\s+Server\s+` +
		`Error(?s:.*)reads\s+the\s+group\s+to\s+send\s+its\s+tenant\s+in\s+the\s+` +
		`request\s+for\s+user\s+"alice"`

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckStored("groups/group:engineering", "users/alice"),
		Steps: []resource.TestStep{
			{
				PreConfig: func() {
					stop = m.FailRequests(http.MethodGet, groupsPath+"/direct/group:engineering",
						http.StatusInternalServerError, 0)
				},
				Config: config,
				ExpectError: regexp.MustCompile(`Unable to create group member(?s:.*)` +
					readError),
			},
			{
				PreConfig: func() { stop() },
				Config:    config,
			},
			{
				PreConfig: func() {
					stop = m.FailRequests(http.MethodGet, groupsPath+"/direct/group:engineering",
						http.StatusInternalServerError, 0)
				},
				Config:  config,
				Destroy: true,
				ExpectError: regexp.MustCompile(`Unable to delete group member(?s:.*)` +
					readError),
			},
			{
				PreConfig: func() { stop() },
				Config:    config,
				PlanOnly:  true,
			},
		},
	})

	if got := len(m.Requests(http.MethodPut, aliceMemberPath)); got != 1 {
		t.Errorf("PUT %s: got %d requests, want 1", aliceMemberPath, got)
	}
}

// TestGroupMemberListFailsTheCreate fails the list of the group's users that the
// create sends to check that the user is not a member yet, and checks that the
// create fails without adding the user.
func TestGroupMemberListFailsTheCreate(t *testing.T) {
	m := mockpermit.New(t, memberRoutes...)
	stop := m.FailRequests(http.MethodGet, engineeringList, http.StatusInternalServerError, 0)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: memberConfig,
				ExpectError: regexp.MustCompile(`Unable to create group member(?s:.*)Unable ` +
					`to create group member "engineering:alice":(?s:.*)500\s+Internal\s+Server\s+` +
					`Error`),
				Check: checkRequestCount(m, http.MethodPut, aliceMemberPath, 0),
			},
		},
	})
	stop()
}

// TestGroupMemberRemovedOutsideTerraform removes the user from the group outside
// Terraform, and checks that the next plan adds the user again.
func TestGroupMemberRemovedOutsideTerraform(t *testing.T) {
	m := mockpermit.New(t, memberRoutes...)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{Config: memberConfig},
			{
				PreConfig: func() { m.DeleteStored("group_members/group:engineering:alice") },
				Config:    memberConfig,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(memberAddress,
							plancheck.ResourceActionCreate),
					},
				},
				Check: checkRequestCount(m, http.MethodPut, aliceMemberPath, 2),
			},
		},
	})
}

// TestGroupMemberUserThatIsADotSegment checks that a user key of "." or "..", which
// a request path would take as a dot segment, fails the plan.
func TestGroupMemberUserThatIsADotSegment(t *testing.T) {
	for _, user := range []string{".", ".."} {
		t.Run(user, func(t *testing.T) {
			mockpermit.New(t)
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: providerFactories,
				Steps: []resource.TestStep{
					{
						Config: fmt.Sprintf(`
resource "permitio_group_member" "dots" {
  group = "engineering"
  user  = %q
}
`, user),
						PlanOnly: true,
						ExpectError: regexp.MustCompile(`(?s)Invalid Attribute Value Match.*` +
							`value must be none of: \["\." "\.\."\], got: "` +
							regexp.QuoteMeta(user) + `"`),
					},
				},
			})
		})
	}
}
