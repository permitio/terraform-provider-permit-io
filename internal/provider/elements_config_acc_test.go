package provider

import (
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/elements_configs"
)

// TestAccElementsConfig checks against the Permit API that a user management
// Elements config is created with its settings, email notifications, roles at
// their levels and webhook; that an update changes every argument but the key and
// the type, moves one role to another level and takes another off its level; that
// each apply leaves nothing to plan; that it imports by key, without the webhook's
// bearer token, which Permit never returns; and that destroy deletes it.
func TestAccElementsConfig(t *testing.T) {
	testID := acctest.RandomWithPrefix(testAccKeyPrefix)
	configKey := testID + "-users"
	// Permit refuses a webhook URL whose host does not resolve, or resolves to an
	// address that is not public, so the URLs name example.com, which resolves to
	// public addresses. Permit resolves the host on save and sends nothing to it.
	const (
		address       = "permitio_elements_config.users"
		usersWebhook  = "https://example.com/tfacc-users"
		peopleWebhook = "https://example.com/tfacc-people"
	)
	config := func(arguments string) string {
		return providerConfig + fmt.Sprintf(`
			resource "permitio_role" "admin" {
				key  = %q
				name = "Admin"
			}
			resource "permitio_role" "viewer" {
				key  = %q
				name = "Viewer"
			}
			resource "permitio_role" "auditor" {
				key  = %q
				name = "Auditor"
			}
			resource "permitio_elements_config" "users" {
				key           = %q
				elements_type = "user_management"
				%s
			}`, testID+"-admin", testID+"-viewer", testID+"-auditor", configKey, arguments)
	}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckDestroy,
		Steps: []resource.TestStep{
			{
				Config: config(fmt.Sprintf(`
					name                = "Users"
					settings            = jsonencode({ configureType = "RBAC", compact = true })
					email_notifications = true
					roles_to_levels = {
						LEVEL_1 = [permitio_role.admin.key]
						LEVEL_2 = [permitio_role.viewer.key, permitio_role.auditor.key]
					}
					webhook = {
						url          = %q
						bearer_token = "tfacc-token"
					}`, usersWebhook)),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet(address, "id"),
					resource.TestCheckResourceAttrSet(address, "organization_id"),
					resource.TestCheckResourceAttr(address, "settings",
						`{"compact":true,"configureType":"RBAC"}`),
					resource.TestCheckResourceAttr(address, "webhook.bearer_token",
						"tfacc-token"),
					testAccCheckElementsConfig(t, configKey, testAccElementsConfig{
						name:     "Users",
						settings: map[string]string{"configureType": "RBAC", "compact": "1"},
						email:    true,
						levels: map[string][]string{
							"LEVEL_1": {testID + "-admin"},
							"LEVEL_2": {testID + "-auditor", testID + "-viewer"},
						},
						webhook: usersWebhook,
					}),
				),
			},
			{
				Config: config(fmt.Sprintf(`
					name     = "People"
					settings = jsonencode({ configureType = "REBAC", rows = 25 })
					roles_to_levels = {
						HIDDEN  = [permitio_role.admin.key]
						LEVEL_3 = [permitio_role.viewer.key]
					}
					webhook = {
						url = %q
					}`, peopleWebhook)),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "email_notifications", "false"),
					resource.TestCheckNoResourceAttr(address, "webhook.bearer_token"),
					testAccCheckElementsConfig(t, configKey, testAccElementsConfig{
						name:     "People",
						settings: map[string]string{"configureType": "REBAC", "rows": "25"},
						levels: map[string][]string{
							"HIDDEN": {testID + "-admin"}, "LEVEL_3": {testID + "-viewer"},
						},
						webhook: peopleWebhook,
					}),
				),
			},
			{
				ResourceName:            address,
				ImportState:             true,
				ImportStateId:           configKey,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"webhook.bearer_token"},
			},
		},
	})
}

// TestAccElementsConfigTypes checks against the Permit API that a configuration
// of each Elements type that TestAccElementsConfig does not cover is created with
// only its required arguments: that the read after the create holds no setting or
// role level the plan did not have, so the apply succeeds and leaves nothing to
// plan; that each imports by key; and that destroy deletes them.
func TestAccElementsConfigTypes(t *testing.T) {
	testID := acctest.RandomWithPrefix(testAccKeyPrefix)
	elementsTypes := []string{"audit_log", "approval_flow", "approval_management"}
	var configs strings.Builder
	for _, elementsType := range elementsTypes {
		fmt.Fprintf(&configs, `
			resource "permitio_elements_config" %q {
				key           = %q
				name          = %q
				elements_type = %q
			}`, elementsType, testID+"-"+elementsType, elementsType, elementsType)
	}

	checks := []resource.TestCheckFunc{}
	steps := []resource.TestStep{{Config: providerConfig + configs.String()}}
	for _, elementsType := range elementsTypes {
		address := "permitio_elements_config." + elementsType
		checks = append(checks,
			resource.TestCheckResourceAttr(address, "elements_type", elementsType),
			resource.TestCheckNoResourceAttr(address, "roles_to_levels.%"),
			resource.TestCheckNoResourceAttr(address, "webhook.url"),
			resource.TestCheckNoResourceAttr(address, "settings"),
		)
		steps = append(steps, resource.TestStep{
			ResourceName:      address,
			ImportState:       true,
			ImportStateId:     testID + "-" + elementsType,
			ImportStateVerify: true,
		})
	}
	steps[0].Check = resource.ComposeAggregateTestCheckFunc(checks...)

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckDestroy,
		Steps:                    steps,
	})
}

// testAccElementsConfig is what an Elements config holds in Permit: its settings
// as text, with a boolean as 1 or 0, and the role keys at each level but
// UNCONFIGURED, sorted. Permit stores a boolean setting as 1 or 0, or, in newer
// versions, as the boolean.
type testAccElementsConfig struct {
	name     string
	settings map[string]string
	email    bool
	levels   map[string][]string
	webhook  string
}

// testAccCheckElementsConfig checks through the API that the Elements config with
// key key holds want.
func testAccCheckElementsConfig(
	t *testing.T, key string, want testAccElementsConfig,
) resource.TestCheckFunc {
	return func(*terraform.State) error {
		api, err := testAccAPIClient(t.Context())
		if err != nil {
			return fmt.Errorf("building the client to check Elements config %s: %w", key, err)
		}
		var config elements_configs.ConfigRead
		err = api.Do(t.Context(), http.MethodGet, api.ElementsURL("config", key), nil, &config)
		if err != nil {
			return fmt.Errorf("getting Elements config %s: %w", key, err)
		}
		got := testAccElementsConfig{
			name: config.Name, email: config.EmailNotifications,
			settings: map[string]string{}, levels: map[string][]string{},
		}
		for name, value := range config.Settings {
			switch value {
			case true:
				value = 1
			case false:
				value = 0
			}
			got.settings[name] = fmt.Sprint(value)
		}
		for level, roles := range config.RolesToLevels {
			if level == "UNCONFIGURED" || len(roles) == 0 {
				continue
			}
			for _, role := range roles {
				got.levels[level] = append(got.levels[level], role.Key)
			}
			slices.Sort(got.levels[level])
		}
		if config.Webhook != nil {
			got.webhook = config.Webhook.URL
		}
		if !reflect.DeepEqual(got, want) {
			return fmt.Errorf("Elements config %s holds %+v in Permit, want %+v", key, got, want)
		}
		return nil
	}
}
