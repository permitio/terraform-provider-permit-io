package email_configurations_test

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
)

var providerFactories = map[string]func() (tfprotov6.ProviderServer, error){
	"permitio": providerserver.NewProtocol6WithError(provider.New("test")()),
}

const (
	address        = "permitio_email_configuration.this"
	stored         = "email_configurations/config"
	factsPath      = "/v2/facts/" + mockpermit.ProjectID + "/" + mockpermit.EnvironmentID
	configsPath    = factsPath + "/email_configurations"
	smtpSecret     = "smtp-pass-fake" //nolint:gosec // G101: a placeholder the mock takes.
	mailgunSecret  = "mg-key-fake"    //nolint:gosec // G101: a placeholder the mock takes.
	scopeArguments = `
  project_id     = "` + mockpermit.ProjectID + `"
  environment_id = "` + mockpermit.EnvironmentID + `"`
)

// smtpConfig is an SMTP email configuration with host in smtp.host, and the secret
// smtpSecret in smtp.password.
func smtpConfig(host string) string {
	return fmt.Sprintf(`
resource "permitio_email_configuration" "this" {%s
  email_provider_type = "smtp"
  smtp = {
    host         = %q
    port         = 587
    username     = "mailer"
    password     = %q
    from_address = "noreply@example.com"
  }
}
`, scopeArguments, host, smtpSecret)
}

// mailgunConfig is a Mailgun email configuration with the secret mailgunSecret in
// mailgun.api_key.
func mailgunConfig() string {
	return fmt.Sprintf(`
resource "permitio_email_configuration" "this" {%s
  email_provider_type = "mailgun"
  mailgun = {
    api_key      = %q
    domain       = "mg.example.com"
    region       = "eu"
    from_address = "noreply@example.com"
  }
}
`, scopeArguments, mailgunSecret)
}

// smtpBody returns the upsert body the provider sends for smtpConfig with host.
func smtpBody(host string) string {
	return fmt.Sprintf(`{
		"email_provider_type": "smtp", "host": %q, "port": 587, "username": "mailer",
		"password": %q, "from_address": "noreply@example.com"
	}`, host, smtpSecret)
}

// TestEmailConfigurationSMTPLifecycle creates an SMTP configuration, updates its
// host in place, and imports it, checking the exact upsert bodies, that the API's
// answer without the password leaves no diff after a refresh, that the mock stores
// the password, and that destroy sends no delete and leaves the configuration in
// Permit.
func TestEmailConfigurationSMTPLifecycle(t *testing.T) {
	m := mockpermit.New(t, mockpermit.EmailConfigurations)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             checkConfigurationKept(m),
		Steps: []resource.TestStep{
			{
				Config: smtpConfig("smtp.example.com"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet(address, "id"),
					resource.TestCheckResourceAttr(address, "organization_id",
						mockpermit.OrganizationID),
					resource.TestCheckResourceAttr(address, "project_id", mockpermit.ProjectID),
					resource.TestCheckResourceAttr(address, "environment_id",
						mockpermit.EnvironmentID),
					resource.TestCheckResourceAttr(address, "email_provider_type", "smtp"),
					resource.TestCheckResourceAttr(address, "smtp.host", "smtp.example.com"),
					resource.TestCheckResourceAttr(address, "smtp.port", "587"),
					resource.TestCheckResourceAttr(address, "smtp.username", "mailer"),
					resource.TestCheckResourceAttr(address, "smtp.password", smtpSecret),
					resource.TestCheckResourceAttr(address, "smtp.from_address",
						"noreply@example.com"),
					resource.TestCheckNoResourceAttr(address, "mailgun.%"),
					m.CheckRequests(http.MethodPost, configsPath, smtpBody("smtp.example.com")),
					m.CheckStoredJSON(stored, "password", `"`+smtpSecret+`"`),
				),
			},
			{
				Config: smtpConfig("smtp2.example.com"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "smtp.host", "smtp2.example.com"),
					resource.TestCheckResourceAttr(address, "smtp.password", smtpSecret),
					m.CheckRequests(http.MethodPost, configsPath,
						smtpBody("smtp.example.com"), smtpBody("smtp2.example.com")),
				),
			},
			{
				ResourceName:            address,
				ImportState:             true,
				ImportStateId:           mockpermit.ProjectID + ":" + mockpermit.EnvironmentID,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"smtp.password"},
			},
		},
	})

	m.AssertRoutesHit(mockpermit.EmailConfigurations)
}

// TestEmailConfigurationKeepsSecretWhenAPIMasksIt pins that the provider ignores the
// masked SMTP password the API returns on a read and keeps the configured value: a
// second apply of the same configuration refreshes against the mock's masked answer,
// and must plan no change and keep the password in state.
func TestEmailConfigurationKeepsSecretWhenAPIMasksIt(t *testing.T) {
	m := mockpermit.New(t, mockpermit.EmailConfigurations)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             checkConfigurationKept(m),
		Steps: []resource.TestStep{
			{Config: smtpConfig("smtp.example.com")},
			{
				Config: smtpConfig("smtp.example.com"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.TestCheckResourceAttr(address, "smtp.password", smtpSecret),
			},
		},
	})
}

// TestEmailConfigurationMailgunLifecycle creates a Mailgun configuration and checks
// the upsert body, that the mock stores the API key, and that the API key never
// shows as a diff after the refresh.
func TestEmailConfigurationMailgunLifecycle(t *testing.T) {
	m := mockpermit.New(t, mockpermit.EmailConfigurations)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             checkConfigurationKept(m),
		Steps: []resource.TestStep{
			{
				Config: mailgunConfig(),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "email_provider_type", "mailgun"),
					resource.TestCheckResourceAttr(address, "mailgun.api_key", mailgunSecret),
					resource.TestCheckResourceAttr(address, "mailgun.domain", "mg.example.com"),
					resource.TestCheckResourceAttr(address, "mailgun.region", "eu"),
					resource.TestCheckResourceAttr(address, "mailgun.from_address",
						"noreply@example.com"),
					resource.TestCheckNoResourceAttr(address, "smtp.%"),
					m.CheckRequests(http.MethodPost, configsPath, fmt.Sprintf(`{
						"email_provider_type": "mailgun", "api_key": %q,
						"domain": "mg.example.com", "region": "eu",
						"from_address": "noreply@example.com"
					}`, mailgunSecret)),
					m.CheckStoredJSON(stored, "api_key", `"`+mailgunSecret+`"`),
				),
			},
		},
	})
}

// TestEmailConfigurationProviderTypeChange changes a configuration from SMTP to
// Mailgun and checks that Terraform updates it in place, the upsert sends the
// Mailgun body, and the state drops the smtp block for a mailgun one.
func TestEmailConfigurationProviderTypeChange(t *testing.T) {
	m := mockpermit.New(t, mockpermit.EmailConfigurations)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             checkConfigurationKept(m),
		Steps: []resource.TestStep{
			{Config: smtpConfig("smtp.example.com")},
			{
				Config: mailgunConfig(),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "email_provider_type", "mailgun"),
					resource.TestCheckResourceAttr(address, "mailgun.api_key", mailgunSecret),
					resource.TestCheckNoResourceAttr(address, "smtp.%"),
				),
			},
		},
	})
}

// TestEmailConfigurationRequiresOneMatchingBlock checks the plan-time errors of the
// exactly-one-of rule: the block of the provider type must be set and the other
// must not, and the provider type must be one the provider knows.
func TestEmailConfigurationRequiresOneMatchingBlock(t *testing.T) {
	smtpBlock := `
  smtp = {
    host = "smtp.example.com", port = 587, username = "u",
    password = "p-fake", from_address = "from@example.com"
  }`
	mailgunBlock := `
  mailgun = {
    api_key = "k-fake", domain = "mg.example.com", region = "eu",
    from_address = "from@example.com"
  }`
	tests := []struct {
		name, providerType, blocks, wantError string
	}{
		{"smtp without a block", "smtp", "", "the smtp block must be set"},
		{"smtp with a mailgun block", "smtp", mailgunBlock, "the mailgun block must not be set"},
		{"mailgun without a block", "mailgun", "", "the mailgun block must be set"},
		{"mailgun with an smtp block", "mailgun", smtpBlock, "the smtp block must not be set"},
		{"an unknown provider type", "sendgrid", smtpBlock,
			`email_provider_type value must be one of`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mockpermit.New(t)
			config := fmt.Sprintf(`
resource "permitio_email_configuration" "this" {%s
  email_provider_type = %q%s
}
`, scopeArguments, tt.providerType, tt.blocks)

			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: providerFactories,
				Steps: []resource.TestStep{
					{
						Config:      config,
						PlanOnly:    true,
						ExpectError: regexp.MustCompile(wordsPattern(tt.wantError)),
					},
				},
			})
		})
	}
}

// TestEmailConfigurationCreateErrorSetsNoState checks that a 4xx on the upsert the
// create sends surfaces a diagnostic and leaves nothing in state.
func TestEmailConfigurationCreateErrorSetsNoState(t *testing.T) {
	m := mockpermit.New(t, mockpermit.EmailConfigurations)
	m.FailRequests(http.MethodPost, configsPath, http.StatusBadRequest, 0)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: smtpConfig("smtp.example.com"),
				ExpectError: regexp.MustCompile(
					wordsPattern(`Unable to create email configuration`)),
			},
		},
	})
}

// TestEmailConfigurationReadErrorKeepsState checks that a 4xx other than a 404 on the
// read of a created configuration surfaces a diagnostic, and that the configuration
// is read again once the API answers.
func TestEmailConfigurationReadErrorKeepsState(t *testing.T) {
	m := mockpermit.New(t, mockpermit.EmailConfigurations)
	var stop func()

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             checkConfigurationKept(m),
		Steps: []resource.TestStep{
			{Config: smtpConfig("smtp.example.com")},
			{
				PreConfig: func() {
					stop = m.FailRequests(http.MethodGet, configsPath, http.StatusBadRequest, 0)
				},
				Config: smtpConfig("smtp.example.com"),
				ExpectError: regexp.MustCompile(
					wordsPattern(`Unable to read email configuration`)),
			},
			{
				PreConfig: func() { stop() },
				Config:    smtpConfig("smtp.example.com"),
				Check:     resource.TestCheckResourceAttr(address, "smtp.host", "smtp.example.com"),
			},
		},
	})
}

// checkConfigurationKept is a CheckDestroy that fails unless the mock still holds
// the configuration, which the API keeps because it has no delete, and the destroy
// sent no delete request.
func checkConfigurationKept(m *mockpermit.Server) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		if err := m.CheckStored(stored)(s); err != nil {
			return err
		}
		if reqs := m.RequestsUnder(http.MethodDelete, factsPath); len(reqs) > 0 {
			return fmt.Errorf("destroy sent %d DELETE requests under %s, want none",
				len(reqs), factsPath)
		}
		return nil
	}
}

// wordsPattern matches text with any run of spaces in place of each space, so that
// it matches the line breaks Terraform wraps a diagnostic with.
func wordsPattern(text string) string {
	return strings.Join(strings.Fields(regexp.QuoteMeta(text)), `\s+`)
}
