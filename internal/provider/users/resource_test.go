package users_test

import (
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
)

const (
	usersPath   = "/v2/facts/" + mockpermit.ProjectID + "/" + mockpermit.EnvironmentID + "/users"
	userAddress = "permitio_user.ci"
)

// userConfig returns the permitio_user ci with key ci-bot and the arguments in
// arguments.
func userConfig(arguments string) string {
	return fmt.Sprintf(`
resource "permitio_user" "ci" {
  key = "ci-bot"
%s
}
`, arguments)
}

// TestUserCreateUpdateDestroy runs permitio_user through Terraform against the mock
// Permit API and checks the exact bodies the provider sends. The update changes the
// first name and removes the email, the last name and the attributes, which it
// sends as null and {} so that Permit clears them. Each apply is followed by a plan
// with no changes, with the email's local part kept in the case it was written in,
// as Permit keeps it.
func TestUserCreateUpdateDestroy(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Users)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: userConfig(`
  email      = "CI.Bot@example.com"
  first_name = "CI"
  last_name  = "Bot"
  attributes = jsonencode({ team = "platform", account = 9007199254740993 })
`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(userAddress, "id", mockpermit.ObjectID(1)),
					resource.TestCheckResourceAttr(userAddress, "organization_id",
						mockpermit.OrganizationID),
					resource.TestCheckResourceAttr(userAddress, "project_id",
						mockpermit.ProjectID),
					resource.TestCheckResourceAttr(userAddress, "environment_id",
						mockpermit.EnvironmentID),
					resource.TestCheckResourceAttr(userAddress, "key", "ci-bot"),
					resource.TestCheckResourceAttr(userAddress, "email", "CI.Bot@example.com"),
					resource.TestCheckResourceAttr(userAddress, "first_name", "CI"),
					resource.TestCheckResourceAttr(userAddress, "last_name", "Bot"),
					resource.TestCheckResourceAttr(userAddress, "attributes",
						`{"account":9007199254740993,"team":"platform"}`),
					m.CheckRequests(http.MethodPost, usersPath, `{
						"key": "ci-bot", "email": "CI.Bot@example.com", "first_name": "CI",
						"last_name": "Bot",
						"attributes": {"team": "platform", "account": 9007199254740993}
					}`),
				),
			},
			{
				Config: userConfig(`
  first_name = "Release"
`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(userAddress,
							plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(userAddress, "id", mockpermit.ObjectID(1)),
					resource.TestCheckResourceAttr(userAddress, "first_name", "Release"),
					resource.TestCheckNoResourceAttr(userAddress, "email"),
					resource.TestCheckNoResourceAttr(userAddress, "last_name"),
					resource.TestCheckNoResourceAttr(userAddress, "attributes"),
					m.CheckRequests(http.MethodPatch, usersPath+"/ci-bot", `{
						"email": null, "first_name": "Release", "last_name": null,
						"attributes": {}
					}`),
					m.CheckStoredJSON("users/ci-bot", "email", "null"),
					m.CheckStoredJSON("users/ci-bot", "last_name", "null"),
					m.CheckStoredJSON("users/ci-bot", "attributes", "{}"),
				),
			},
		},
	})

	m.AssertRoutesHit(mockpermit.Users)
}

// TestUserWithoutOptionalArguments checks that a user created with only a key sends
// only the key, and that attributes written as an empty object stay an empty
// object in the state, with no change planned.
func TestUserWithoutOptionalArguments(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Users)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: userConfig(""),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckNoResourceAttr(userAddress, "email"),
					resource.TestCheckNoResourceAttr(userAddress, "first_name"),
					resource.TestCheckNoResourceAttr(userAddress, "last_name"),
					resource.TestCheckNoResourceAttr(userAddress, "attributes"),
					m.CheckRequests(http.MethodPost, usersPath, `{"key": "ci-bot"}`),
				),
			},
			{
				Config: userConfig(`
  attributes = jsonencode({})
`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(userAddress, "attributes", "{}"),
					m.CheckRequests(http.MethodPatch, usersPath+"/ci-bot", `{
						"email": null, "first_name": null, "last_name": null,
						"attributes": {}
					}`),
				),
			},
		},
	})
}

// TestUserRestoresChangesMadeOutsideTerraform changes the user's email, name and
// attributes in the mock, as an application that syncs the user would, and checks
// that the plan updates the user and the apply sets them back.
func TestUserRestoresChangesMadeOutsideTerraform(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Users)
	config := userConfig(`
  email      = "ci@example.com"
  attributes = jsonencode({ team = "platform" })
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
					m.SetStored("users/ci-bot", map[string]any{
						"email":      "bot@example.com",
						"last_name":  "Synced",
						"attributes": map[string]any{"team": "ops", "region": "eu"},
					})
				},
				Config: config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(userAddress,
							plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					m.CheckStoredJSON("users/ci-bot", "email", `"ci@example.com"`),
					m.CheckStoredJSON("users/ci-bot", "last_name", "null"),
					m.CheckStoredJSON("users/ci-bot", "attributes", `{"team":"platform"}`),
				),
			},
		},
	})
}

// TestUserCreateOfAnExistingUserSaysToImport creates a user whose key the mock
// already holds, as one an application synced would be, and checks that the create
// fails with the API's answer and the import command instead of taking the user
// over, that the import brings the user into the state, and that the next apply
// sets it to the configuration and destroy deletes it.
func TestUserCreateOfAnExistingUserSaysToImport(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Users)
	m.AddUser(`{"key": "ci-bot", "email": "old@example.com"}`)
	config := userConfig(`
  email = "ci@example.com"
`)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: config,
				ExpectError: regexp.MustCompile(`(?s)Unable to create user.*` +
					wordsPattern(`Unable to create user "ci-bot": 409 Conflict: user ci-bot `+
						`already exists`) + `.*` +
					wordsPattern(`terraform import permitio_user.<name> "ci-bot"`)),
			},
			{
				Config:             config,
				ResourceName:       userAddress,
				ImportState:        true,
				ImportStateId:      "ci-bot",
				ImportStatePersist: true,
			},
			{
				Config: config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(userAddress,
							plancheck.ResourceActionUpdate),
					},
				},
				Check: m.CheckStoredJSON("users/ci-bot", "email", `"ci@example.com"`),
			},
		},
	})
}

// TestUserWithRoleAssignment creates a user, a role, a tenant and the user's
// assignment of the role in the tenant in one apply, with the assignment's user
// set from the user's key, and checks that Terraform creates the user before the
// assignment and, on destroy, removes the assignment before the user.
func TestUserWithRoleAssignment(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Users, mockpermit.Roles, mockpermit.Tenants,
		mockpermit.RoleAssignments)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy: resource.ComposeAggregateTestCheckFunc(
			m.CheckEmpty,
			m.CheckRequests(http.MethodDelete, usersPath+"/ci-bot/roles",
				`{"role": "deployer", "tenant": "acme"}`),
		),
		Steps: []resource.TestStep{
			{
				Config: userConfig(`
  email = "ci@example.com"
`) + `
resource "permitio_role" "deployer" {
  key         = "deployer"
  name        = "Deployer"
  permissions = []
  extends     = []
}

resource "permitio_tenant" "acme" {
  key  = "acme"
  name = "Acme"
}

resource "permitio_role_assignment" "ci_deployer" {
  user   = permitio_user.ci.key
  role   = permitio_role.deployer.key
  tenant = permitio_tenant.acme.key
}
`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("permitio_role_assignment.ci_deployer",
						"user", "ci-bot"),
					m.CheckStored("role_assignments/ci-bot:deployer:acme:", "roles/deployer",
						"tenants/acme", "users/ci-bot"),
				),
			},
		},
	})
}

// TestUserInvalidArguments checks the plan-time errors of the arguments a
// configuration can get wrong: a key with a character the API does not allow or
// one that is a dot path segment, an email that is not an address or that Permit
// would store in another form, and attributes that are not a JSON object.
func TestUserInvalidArguments(t *testing.T) {
	mockpermit.New(t)
	tests := []struct {
		name, config string
		wantError    *regexp.Regexp
	}{
		{
			name: "key with a space",
			config: `
resource "permitio_user" "ci" {
  key = "ci bot"
}
`,
			wantError: regexp.MustCompile(`(?s)Invalid Attribute Value Match.*` +
				wordsPattern(`must hold only letters, digits, |, @, +, -, . and _`)),
		},
		{
			name: "key that is a dot path segment",
			config: `
resource "permitio_user" "ci" {
  key = ".."
}
`,
			wantError: regexp.MustCompile(`(?s)Invalid Attribute Value Match.*` +
				wordsPattern(`value must be none of: ["." ".."], got: ".."`)),
		},
		{
			name: "email with an uppercase domain",
			config: `
resource "permitio_user" "ci" {
  key   = "ci-bot"
  email = "CI@Example.com"
}
`,
			wantError: regexp.MustCompile(`(?s)User email Permit would change.*` +
				wordsPattern(`Set email to "CI@example.com".`)),
		},
		{
			name: "email that is not an address",
			config: `
resource "permitio_user" "ci" {
  key   = "ci-bot"
  email = ""
}
`,
			wantError: regexp.MustCompile(`Invalid user email`),
		},
		{
			name: "attributes not an object",
			config: `
resource "permitio_user" "ci" {
  key        = "ci-bot"
  attributes = jsonencode(["platform"])
}
`,
			wantError: regexp.MustCompile(`Invalid user attributes`),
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

// wordsPattern matches text with any run of spaces in place of each space, so that
// it matches the line breaks Terraform wraps a diagnostic with.
func wordsPattern(text string) string {
	return strings.Join(strings.Fields(regexp.QuoteMeta(text)), `\s+`)
}
