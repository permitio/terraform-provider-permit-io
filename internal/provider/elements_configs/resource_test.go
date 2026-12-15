package elements_configs_test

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
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
	"github.com/permitio/terraform-provider-permit-io/internal/provider"
)

var providerFactories = map[string]func() (tfprotov6.ProviderServer, error){
	"permitio": providerserver.NewProtocol6WithError(provider.New("test")()),
}

const (
	elementsPath = "/v2/elements/" + mockpermit.ProjectID + "/" + mockpermit.EnvironmentID
	configsPath  = elementsPath + "/config"
	configPath   = configsPath + "/users"
	address      = "permitio_elements_config.users"
	stored       = "elements_configs/users"
)

// rolesConfig is the top-level roles admin, editor and viewer, created one after
// the other, so that the Elements config gets ID 4 in the mock.
const rolesConfig = `
resource "permitio_role" "admin" {
  key  = "admin"
  name = "Admin"
}

resource "permitio_role" "editor" {
  key        = "editor"
  name       = "Editor"
  depends_on = [permitio_role.admin]
}

resource "permitio_role" "viewer" {
  key        = "viewer"
  name       = "Viewer"
  depends_on = [permitio_role.editor]
}
`

// usersConfig returns the roles and the users Elements config with the arguments
// in arguments, besides key.
func usersConfig(arguments string) string {
	return rolesConfig + fmt.Sprintf(`
resource "permitio_elements_config" "users" {
  key = "users"
%s
}
`, arguments)
}

// TestElementsConfigCreateUpdateDestroy runs permitio_elements_config through
// Terraform against the mock Permit API, which reproduces the API's update and
// roles behavior, and checks the exact bodies the provider sends. The create sets
// every argument. The update changes every one but the key and the type: it sends
// all of them, the bearer token removed from the configuration as null, and the
// role taken off its level at UNCONFIGURED. Then removing the settings and the roles
// sends {} and every role at UNCONFIGURED. Each apply is followed by a plan with no
// changes, though the mock stores and returns true as 1.
func TestElementsConfigCreateUpdateDestroy(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Roles, mockpermit.ElementsConfigs)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: usersConfig(`
  name                = "Users"
  elements_type       = "user_management"
  settings = jsonencode({
    configureType = "RBAC", compact = true, rows = 9007199254740993
  })
  email_notifications = true
  roles_to_levels = {
    LEVEL_1 = [permitio_role.admin.key]
    LEVEL_2 = [permitio_role.viewer.key, permitio_role.editor.key]
  }
  webhook = {
    url          = "https://hooks.example.com/users"
    bearer_token = "s3cret"
  }
`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "id", mockpermit.ObjectID(4)),
					resource.TestCheckResourceAttr(address, "organization_id",
						mockpermit.OrganizationID),
					resource.TestCheckResourceAttr(address, "project_id", mockpermit.ProjectID),
					resource.TestCheckResourceAttr(address, "environment_id",
						mockpermit.EnvironmentID),
					resource.TestCheckResourceAttr(address, "key", "users"),
					resource.TestCheckResourceAttr(address, "name", "Users"),
					resource.TestCheckResourceAttr(address, "elements_type", "user_management"),
					resource.TestCheckResourceAttr(address, "settings",
						`{"compact":true,"configureType":"RBAC","rows":9007199254740993}`),
					resource.TestCheckResourceAttr(address, "email_notifications", "true"),
					resource.TestCheckResourceAttr(address, "is_active", "false"),
					resource.TestCheckResourceAttr(address, "roles_to_levels.%", "2"),
					resource.TestCheckTypeSetElemAttr(address, "roles_to_levels.LEVEL_1.*",
						"admin"),
					resource.TestCheckResourceAttr(address, "roles_to_levels.LEVEL_2.#", "2"),
					resource.TestCheckTypeSetElemAttr(address, "roles_to_levels.LEVEL_2.*",
						"editor"),
					resource.TestCheckTypeSetElemAttr(address, "roles_to_levels.LEVEL_2.*",
						"viewer"),
					resource.TestCheckResourceAttr(address, "webhook.url",
						"https://hooks.example.com/users"),
					resource.TestCheckResourceAttr(address, "webhook.bearer_token", "s3cret"),
					m.CheckRequests(http.MethodPost, configsPath, `{
						"key": "users", "name": "Users", "elements_type": "user_management",
						"settings": {"configureType": "RBAC", "compact": true,
							"rows": 9007199254740993},
						"email_notifications": true,
						"roles_to_levels": {"LEVEL_1": ["admin"],
							"LEVEL_2": ["editor", "viewer"]},
						"webhook": {"url": "https://hooks.example.com/users",
							"bearer_token": "s3cret"}
					}`),
					m.CheckStoredJSON(stored, "settings",
						`{"compact":1,"configureType":"RBAC","rows":9007199254740993}`),
				),
			},
			{
				Config: usersConfig(`
  name          = "People"
  elements_type = "user_management"
  settings      = jsonencode({ configureType = "REBAC", compact = false })
  roles_to_levels = {
    LEVEL_1 = [permitio_role.viewer.key]
    HIDDEN  = [permitio_role.editor.key]
  }
  webhook = {
    url = "https://hooks.example.com/people"
  }
`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "id", mockpermit.ObjectID(4)),
					resource.TestCheckResourceAttr(address, "name", "People"),
					resource.TestCheckResourceAttr(address, "settings",
						`{"compact":false,"configureType":"REBAC"}`),
					resource.TestCheckResourceAttr(address, "email_notifications", "false"),
					resource.TestCheckResourceAttr(address, "roles_to_levels.%", "2"),
					resource.TestCheckTypeSetElemAttr(address, "roles_to_levels.LEVEL_1.*",
						"viewer"),
					resource.TestCheckTypeSetElemAttr(address, "roles_to_levels.HIDDEN.*",
						"editor"),
					resource.TestCheckResourceAttr(address, "webhook.url",
						"https://hooks.example.com/people"),
					resource.TestCheckNoResourceAttr(address, "webhook.bearer_token"),
					m.CheckRequests(http.MethodPatch, configPath, peopleUpdate),
					m.CheckStoredJSON(stored, "webhook_bearer_token", "null"),
				),
			},
			{
				Config: usersConfig(`
  name          = "People"
  elements_type = "user_management"
  webhook = {
    url = "https://hooks.example.com/people"
  }
`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckNoResourceAttr(address, "settings"),
					resource.TestCheckNoResourceAttr(address, "roles_to_levels.%"),
					m.CheckRequests(http.MethodPatch, configPath, peopleUpdate, `{
						"name": "People", "elements_type": "user_management", "settings": {},
						"email_notifications": false,
						"roles_to_levels": {"UNCONFIGURED": ["editor", "viewer"]},
						"webhook": {"url": "https://hooks.example.com/people",
							"bearer_token": null}
					}`),
					m.CheckStoredJSON(stored, "settings", "{}"),
				),
			},
		},
	})

	m.AssertRoutesHit(mockpermit.ElementsConfigs)
}

// peopleUpdate is the body of the first update of
// TestElementsConfigCreateUpdateDestroy.
const peopleUpdate = `{
	"name": "People", "elements_type": "user_management",
	"settings": {"configureType": "REBAC", "compact": false},
	"email_notifications": false,
	"roles_to_levels": {"LEVEL_1": ["viewer"], "HIDDEN": ["editor"],
		"UNCONFIGURED": ["admin"]},
	"webhook": {"url": "https://hooks.example.com/people", "bearer_token": null}
}`

// TestElementsConfigWithoutOptionalArguments checks that a configuration created
// with only its required arguments sends {} for the settings and the roles, which
// the API requires, and no webhook, and keeps the arguments null in the state; and
// that settings and roles_to_levels written as empty stay empty, with no change
// planned.
func TestElementsConfigWithoutOptionalArguments(t *testing.T) {
	m := mockpermit.New(t, mockpermit.ElementsConfigs)
	config := `
resource "permitio_elements_config" "users" {
  key           = "users"
  name          = "Logs"
  elements_type = "audit_log"
%s
}
`

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: fmt.Sprintf(config, ""),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckNoResourceAttr(address, "settings"),
					resource.TestCheckNoResourceAttr(address, "roles_to_levels.%"),
					resource.TestCheckNoResourceAttr(address, "webhook.url"),
					resource.TestCheckResourceAttr(address, "email_notifications", "false"),
					m.CheckRequests(http.MethodPost, configsPath, `{
						"key": "users", "name": "Logs", "elements_type": "audit_log",
						"settings": {}, "email_notifications": false, "roles_to_levels": {}
					}`),
				),
			},
			{
				Config: fmt.Sprintf(config, `
  settings        = jsonencode({})
  roles_to_levels = {}
`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "settings", "{}"),
					resource.TestCheckResourceAttr(address, "roles_to_levels.%", "0"),
				),
			},
		},
	})
}

// TestElementsConfigWebhookRemovalReplaces adds a webhook to a configuration
// without one, which updates it in place, and then removes the webhook, which the
// API cannot do: the plan replaces the configuration, and the new one has no
// webhook.
func TestElementsConfigWebhookRemovalReplaces(t *testing.T) {
	m := mockpermit.New(t, mockpermit.ElementsConfigs)
	config := `
resource "permitio_elements_config" "users" {
  key           = "users"
  name          = "Users"
  elements_type = "user_management"
%s
}
`
	webhook := `
  webhook = {
    url = "https://hooks.example.com"
  }
`

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: fmt.Sprintf(config, ""),
			},
			{
				Config: fmt.Sprintf(config, webhook),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "id", mockpermit.ObjectID(1)),
					resource.TestCheckResourceAttr(address, "webhook.url",
						"https://hooks.example.com"),
				),
			},
			{
				Config: fmt.Sprintf(config, ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address,
							plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "id", mockpermit.ObjectID(3)),
					resource.TestCheckNoResourceAttr(address, "webhook.url"),
					m.CheckStoredJSON(stored, "webhook", "null"),
				),
			},
		},
	})
}

// TestElementsConfigUnknownWebhookReplaces gives a configuration with a webhook a
// webhook that is known only at apply, a conditional on the ID of a role that the
// same apply creates. It could turn out null, which an update cannot apply, so the
// plan replaces the configuration, and the new one has the webhook it resolves to.
func TestElementsConfigUnknownWebhookReplaces(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Roles, mockpermit.ElementsConfigs)
	config := `
resource "permitio_elements_config" "users" {
  key           = "users"
  name          = "Users"
  elements_type = "user_management"
  webhook = %s
}
`
	const webhook = `{ url = "https://hooks.example.com" }`

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: fmt.Sprintf(config, webhook),
				Check:  resource.TestCheckResourceAttr(address, "id", mockpermit.ObjectID(1)),
			},
			{
				Config: `
resource "permitio_role" "admin" {
  key  = "admin"
  name = "Admin"
}
` + fmt.Sprintf(config, `permitio_role.admin.id == "" ? null : `+webhook),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectUnknownValue(address,
							tfjsonpath.New("webhook")),
						plancheck.ExpectResourceAction(address,
							plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrWith(address, "id", func(id string) error {
						if id == mockpermit.ObjectID(1) {
							return fmt.Errorf("id = %s, the ID of the replaced configuration", id)
						}
						return nil
					}),
					resource.TestCheckResourceAttr(address, "webhook.url",
						"https://hooks.example.com"),
				),
			},
		},
	})
}

// TestElementsConfigRestoresChangesMadeOutsideTerraform changes the configuration
// in the mock, as a change in the Permit UI would: its name, settings and email
// notifications, a role moved to another level and a role given a level. It
// checks that the plan updates the configuration and that the apply sets each
// back, taking the added role off its level.
func TestElementsConfigRestoresChangesMadeOutsideTerraform(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Roles, mockpermit.ElementsConfigs)
	config := usersConfig(`
  name            = "Users"
  elements_type   = "user_management"
  settings        = jsonencode({ configureType = "RBAC" })
  roles_to_levels = { LEVEL_1 = [permitio_role.admin.key] }
`)
	var adminID, viewerID string

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: config,
				Check: resource.ComposeAggregateTestCheckFunc(
					readID("permitio_role.admin", &adminID),
					readID("permitio_role.viewer", &viewerID),
				),
			},
			{
				PreConfig: func() {
					m.SetStored(stored, map[string]any{
						"name":                "Renamed",
						"settings":            map[string]any{"configureType": "REBAC"},
						"email_notifications": true,
						"role_levels":         map[string]any{adminID: "LEVEL_2", viewerID: "HIDDEN"},
					})
				},
				Config: config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					m.CheckRequests(http.MethodPatch, configPath, `{
						"name": "Users", "elements_type": "user_management",
						"settings": {"configureType": "RBAC"}, "email_notifications": false,
						"roles_to_levels": {"LEVEL_1": ["admin"], "UNCONFIGURED": ["viewer"]}
					}`),
					func(s *terraform.State) error {
						return m.CheckStoredJSON(stored, "role_levels", fmt.Sprintf(
							`{"%s":"LEVEL_1","%s":"UNCONFIGURED"}`, adminID, viewerID))(s)
					},
					m.CheckStoredJSON(stored, "name", `"Users"`),
					m.CheckStoredJSON(stored, "email_notifications", "false"),
				),
			},
		},
	})
}

// readID sets id to the id attribute of the resource at address.
func readID(address string, id *string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		state, ok := s.RootModule().Resources[address]
		if !ok {
			return fmt.Errorf("%s is not in state", address)
		}
		*id = state.Primary.Attributes["id"]
		return nil
	}
}

// TestElementsConfigImport imports a configuration by its key, and checks that the
// import holds every attribute but the webhook's bearer token, which the API never
// returns, and that its settings are as the API stores them, with 0 for false.
func TestElementsConfigImport(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Roles, mockpermit.ElementsConfigs)
	config := usersConfig(`
  name            = "Users"
  elements_type   = "user_management"
  settings        = jsonencode({ configureType = "RBAC", compact = false })
  roles_to_levels = { HIDDEN = [permitio_role.viewer.key] }
  webhook = {
    url          = "https://hooks.example.com"
    bearer_token = "s3cret"
  }
`)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: config,
			},
			{
				ResourceName:            address,
				ImportState:             true,
				ImportStateId:           "users",
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"settings", "webhook.bearer_token"},
				ImportStateCheck: func(states []*terraform.InstanceState) error {
					if len(states) != 1 {
						return fmt.Errorf("imported %d objects, want 1", len(states))
					}
					attributes := states[0].Attributes
					const want = `{"compact":0,"configureType":"RBAC"}`
					if got := attributes["settings"]; got != want {
						return fmt.Errorf("imported settings = %s, want %s", got, want)
					}
					if token, ok := attributes["webhook.bearer_token"]; ok {
						return fmt.Errorf("imported a bearer token %q, want none", token)
					}
					return nil
				},
			},
		},
	})
}

// TestElementsConfigFirstApplyAfterImport imports a configuration made outside
// Terraform, with a false setting and a webhook with a bearer token, and checks
// what the import docs say: the first plan updates it in place, for the setting
// Permit stores as 0 and the bearer token Permit never returns, and once that is
// applied nothing is left to plan.
func TestElementsConfigFirstApplyAfterImport(t *testing.T) {
	m := mockpermit.New(t, mockpermit.ElementsConfigs)
	config := `
resource "permitio_elements_config" "users" {
  key           = "users"
  name          = "Users"
  elements_type = "user_management"
  settings      = jsonencode({ compact = false })
  webhook = {
    url          = "https://hooks.example.com"
    bearer_token = "s3cret"
  }
}
`

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				PreConfig: func() {
					request, err := http.NewRequest(http.MethodPost, m.URL+configsPath,
						strings.NewReader(`{"key": "users", "name": "Users",
							"elements_type": "user_management",
							"settings": {"compact": false}, "roles_to_levels": {},
							"webhook": {"url": "https://hooks.example.com",
								"bearer_token": "s3cret"}}`))
					if err != nil {
						t.Fatalf("building the request that creates the configuration: %v", err)
					}
					request.Header.Set("Authorization", "Bearer "+mockpermit.APIKey)
					request.Header.Set("Content-Type", "application/json")
					response, err := http.DefaultClient.Do(request)
					if err != nil {
						t.Fatalf("creating the configuration outside Terraform: %v", err)
					}
					defer response.Body.Close()
					if response.StatusCode != http.StatusOK {
						t.Fatalf("creating the configuration outside Terraform: status %s",
							response.Status)
					}
				},
				ResourceName:       address,
				ImportState:        true,
				ImportStateId:      "users",
				ImportStatePersist: true,
				Config:             config,
				Check: resource.TestCheckResourceAttr(address, "settings",
					`{"compact":0}`),
			},
			{
				Config: config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "settings", `{"compact":false}`),
					resource.TestCheckResourceAttr(address, "webhook.bearer_token", "s3cret"),
				),
			},
		},
	})
}

// TestElementsConfigInvalidArguments checks the plan-time errors of the arguments a
// configuration can get wrong. The tests of package provider check a role named by
// ID.
func TestElementsConfigInvalidArguments(t *testing.T) {
	mockpermit.New(t)
	tests := []struct {
		name, arguments string
		wantError       string
	}{
		{
			name:      "settings not an object",
			arguments: `settings = jsonencode(["RBAC"])`,
			wantError: `Invalid Elements settings`,
		},
		{
			name:      "a setting that is an object",
			arguments: `settings = jsonencode({ theme = { color = "red" } })`,
			wantError: `The setting "theme" is an object`,
		},
		{
			name:      "a setting that is a list",
			arguments: `settings = jsonencode({ roles = ["admin"] })`,
			wantError: `The setting "roles" is a list`,
		},
		{
			name:      "a setting that is null",
			arguments: `settings = jsonencode({ theme = null })`,
			wantError: `The setting "theme" is null`,
		},
		{
			name:      "a setting with a fraction",
			arguments: `settings = jsonencode({ ratio = 1.5 })`,
			wantError: `The setting "ratio" is 1.5`,
		},
		{
			name:      "a setting that is a string of digits",
			arguments: `settings = jsonencode({ rows = " 10 " })`,
			wantError: `The setting "rows" is " 10 ", a string of digits`,
		},
		{
			name:      "an unknown type",
			arguments: `elements_type = "login"`,
			wantError: `elements_type value must be one of`,
		},
		{
			name:      "the operation_approval type",
			arguments: `elements_type = "operation_approval"`,
			wantError: `elements_type value must be one of: ["user_management" "audit_log" ` +
				`"approval_flow" "approval_management"]`,
		},
		{
			name:      "a key with a space",
			arguments: `key = "user management"`,
			wantError: `Attribute key must hold only letters, digits, - and _`,
		},
		{
			name:      "an unknown level",
			arguments: `roles_to_levels = { LEVEL_5 = ["admin"] }`,
			wantError: `LEVEL_5`,
		},
		{
			name:      "the UNCONFIGURED level",
			arguments: `roles_to_levels = { UNCONFIGURED = ["admin"] }`,
			wantError: `UNCONFIGURED`,
		},
		{
			name:      "a level without roles",
			arguments: `roles_to_levels = { LEVEL_1 = [] }`,
			wantError: `set must contain at least 1 elements`,
		},
		{
			name:      "a role at two levels",
			arguments: `roles_to_levels = { LEVEL_1 = ["admin"], HIDDEN = ["admin"] }`,
			wantError: `The role "admin" is at HIDDEN and LEVEL_1`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: providerFactories,
				Steps: []resource.TestStep{
					{
						Config:      invalidConfig(tt.arguments),
						PlanOnly:    true,
						ExpectError: regexp.MustCompile(wordsPattern(tt.wantError)),
					},
				},
			})
		})
	}
}

// invalidConfig returns a configuration with arguments, which override the valid
// value of an argument they set.
func invalidConfig(arguments string) string {
	values := map[string]string{
		"key": `"users"`, "name": `"Users"`, "elements_type": `"user_management"`,
	}
	name, value, _ := strings.Cut(arguments, " = ")
	values[name] = value
	return fmt.Sprintf(`
resource "permitio_elements_config" "users" {
  key           = %s
  name          = %s
  elements_type = %s
%s
}
`, values["key"], values["name"], values["elements_type"],
		strings.Join(extraArgument(name, value), ""))
}

// extraArgument returns the argument name = value as a line, unless it is one that
// invalidConfig always writes.
func extraArgument(name, value string) []string {
	switch name {
	case "key", "name", "elements_type":
		return nil
	}
	return []string{"  " + name + " = " + value + "\n"}
}

// TestElementsConfigCreateConflictSaysToImport creates a configuration whose key
// another one in the same configuration already has in Permit, and checks that the
// error of the create that Permit refuses says how to import it.
func TestElementsConfigCreateConflictSaysToImport(t *testing.T) {
	m := mockpermit.New(t, mockpermit.ElementsConfigs)
	config := `
resource "permitio_elements_config" "users" {
  key           = "users"
  name          = "Users"
  elements_type = "user_management"
}

resource "permitio_elements_config" "users_again" {
  key           = "users"
  name          = "Users"
  elements_type = "user_management"
  depends_on    = [permitio_elements_config.users]
}
`

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: config,
				ExpectError: regexp.MustCompile(`(?s)Unable to create Elements config.*` +
					wordsPattern(`Unable to create Elements config "users": 409 Conflict`) +
					".*" + wordsPattern(`The environment may already have an Elements `+
					`config with the key "users". To manage it with Terraform, import it `+
					`instead of creating it, with an import block or with: terraform `+
					`import permitio_elements_config.<name> "users"`)),
			},
		},
	})
}

// TestElementsConfigReadBackErrors fails the read that follows a create, and then
// the one that follows an update, and checks that each diagnostic says what Permit
// did and what to do next. The configuration whose create was not read back stays
// in the state, tainted, so the next apply replaces it and leaves one in Permit.
// The plans do not refresh, so that the only read in a step is the one after the
// request.
func TestElementsConfigReadBackErrors(t *testing.T) {
	m := mockpermit.New(t, mockpermit.ElementsConfigs)
	config := `
resource "permitio_elements_config" "users" {
  key           = "users"
  name          = "%s"
  elements_type = "user_management"
}
`
	var stop func()

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		AdditionalCLIOptions: &resource.AdditionalCLIOptions{
			Plan: resource.PlanOptions{NoRefresh: true},
		},
		CheckDestroy: m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				PreConfig: func() {
					stop = m.FailRequests(http.MethodGet, configPath,
						http.StatusInternalServerError, 0)
				},
				Config: fmt.Sprintf(config, "Users"),
				ExpectError: regexp.MustCompile(`(?s)Unable to read Elements config.*` +
					wordsPattern("Permit created the configuration, but the provider could "+
						"not read it back. It stays in the state, tainted, so the next "+
						"apply replaces it; run terraform untaint to keep it instead.")),
			},
			{
				PreConfig: func() { stop() },
				Config:    fmt.Sprintf(config, "Users"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address,
							plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					m.CheckStored(stored),
					resource.TestCheckResourceAttrSet(address, "id"),
				),
			},
			{
				PreConfig: func() {
					stop = m.FailRequests(http.MethodGet, configPath,
						http.StatusInternalServerError, 0)
				},
				Config: fmt.Sprintf(config, "People"),
				ExpectError: regexp.MustCompile(`(?s)Unable to read Elements config.*` +
					wordsPattern("Permit updated the configuration, but the provider could "+
						"not read it back. The next refresh reads it from Permit; a changed "+
						"webhook bearer_token, which Permit never returns, shows as a change "+
						"again.")),
			},
			{
				PreConfig: func() { stop() },
				Config:    fmt.Sprintf(config, "People"),
				Check:     m.CheckStoredJSON(stored, "name", `"People"`),
			},
		},
	})
}

// wordsPattern matches text with any run of spaces in place of each space, so that
// it matches the line breaks Terraform wraps a diagnostic with.
func wordsPattern(text string) string {
	return strings.Join(strings.Fields(regexp.QuoteMeta(text)), `\s+`)
}
