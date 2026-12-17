package email_templates_test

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
	templatesBase = "/v2/facts/" + mockpermit.ProjectID + "/" + mockpermit.EnvironmentID +
		"/email_templates/"
	userMgmtPath = templatesBase + "user_management"
	address      = "permitio_email_template.this"
)

// templateConfig returns a user_management template with from_address, subject and
// one invite message content.
func templateConfig(fromAddress, subject, invite string) string {
	return fmt.Sprintf(`
resource "permitio_email_template" "this" {
  template_type = "user_management"
  from_address  = %q
  redirect_to   = "https://app.example.com"
  url_ttl       = "3600"
  subject       = %q
  messages      = { user_management_invite = %q }
}
`, fromAddress, subject, invite)
}

const (
	createBody = `{"from_address": "noreply@example.com",
		"redirect_to": "https://app.example.com", "url_ttl": "3600", "subject": "Welcome",
		"messages": [{"message_type": "user_management_invite", "message_content": "Join"}]}`
	updateBody = `{"from_address": "hello@example.com",
		"redirect_to": "https://app.example.com", "url_ttl": "3600", "subject": "Welcome back",
		"messages": [{"message_type": "user_management_invite",
			"message_content": "Please join"}]}`
)

// TestEmailTemplateCreateUpdateDestroy runs permitio_email_template through
// Terraform against the mock Permit API. The create POSTs the whole template and
// the state reads it back; the update changes fields in place with another POST,
// not a replace, since the template type does not change. The exact bodies are
// checked. The destroy sends no request, so the mock keeps the template.
func TestEmailTemplateCreateUpdateDestroy(t *testing.T) {
	m := mockpermit.New(t, mockpermit.EmailTemplates)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy: func(s *terraform.State) error {
			if err := m.CheckEmpty(s); err != nil {
				return err
			}
			if !m.EmailTemplateUpdated("user_management") {
				return fmt.Errorf("the destroy removed the template from the mock")
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: templateConfig("noreply@example.com", "Welcome", "Join"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet(address, "id"),
					resource.TestCheckResourceAttr(address, "organization_id",
						mockpermit.OrganizationID),
					resource.TestCheckResourceAttr(address, "project_id", mockpermit.ProjectID),
					resource.TestCheckResourceAttr(address, "environment_id",
						mockpermit.EnvironmentID),
					resource.TestCheckResourceAttr(address, "template_type", "user_management"),
					resource.TestCheckResourceAttr(address, "from_address",
						"noreply@example.com"),
					resource.TestCheckResourceAttr(address, "redirect_to",
						"https://app.example.com"),
					resource.TestCheckResourceAttr(address, "url_ttl", "3600"),
					resource.TestCheckResourceAttr(address, "subject", "Welcome"),
					resource.TestCheckResourceAttr(address, "messages.%", "1"),
					resource.TestCheckResourceAttr(address, "messages.user_management_invite",
						"Join"),
					m.CheckRequests(http.MethodPost, userMgmtPath, createBody),
				),
			},
			{
				Config: templateConfig("hello@example.com", "Welcome back", "Please join"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "from_address", "hello@example.com"),
					resource.TestCheckResourceAttr(address, "subject", "Welcome back"),
					resource.TestCheckResourceAttr(address, "messages.user_management_invite",
						"Please join"),
					m.CheckRequests(http.MethodPost, userMgmtPath, createBody, updateBody),
				),
			},
		},
	})

	m.AssertRoutesHit(mockpermit.EmailTemplates)
}

// TestEmailTemplateMultipleMessages checks that a template with several messages
// keeps each in the state, keyed by message type.
func TestEmailTemplateMultipleMessages(t *testing.T) {
	m := mockpermit.New(t, mockpermit.EmailTemplates)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: `
resource "permitio_email_template" "this" {
  template_type = "approval_flows"
  from_address  = "approvals@example.com"
  redirect_to   = "https://app.example.com"
  url_ttl       = "7200"
  subject       = "Approval"
  messages = {
    approval_flows_deny    = "Denied"
    approval_flows_approve = "Approved"
    approval_flows_request = "Requested"
  }
}
`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "messages.%", "3"),
					resource.TestCheckResourceAttr(address, "messages.approval_flows_deny",
						"Denied"),
					resource.TestCheckResourceAttr(address, "messages.approval_flows_approve",
						"Approved"),
					resource.TestCheckResourceAttr(address, "messages.approval_flows_request",
						"Requested"),
				),
			},
		},
	})
}

// TestEmailTemplateImport imports a template by its template type, and checks that
// the import holds the same attributes the create left.
func TestEmailTemplateImport(t *testing.T) {
	m := mockpermit.New(t, mockpermit.EmailTemplates)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: templateConfig("noreply@example.com", "Welcome", "Join"),
			},
			{
				ResourceName:      address,
				ImportState:       true,
				ImportStateId:     "user_management",
				ImportStateVerify: true,
			},
		},
	})
}

// TestEmailTemplateRestoresChangesMadeOutsideTerraform changes the template in the
// mock, as a change in the Permit UI would, and checks that the plan updates it and
// the apply sets the configured values back.
func TestEmailTemplateRestoresChangesMadeOutsideTerraform(t *testing.T) {
	m := mockpermit.New(t, mockpermit.EmailTemplates)
	config := templateConfig("noreply@example.com", "Welcome", "Join")

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: config,
			},
			{
				PreConfig: func() {
					drift := `{"from_address": "changed@example.com",
						"redirect_to": "https://elsewhere.example", "url_ttl": "99",
						"subject": "Changed", "messages": [{"message_type":
						"user_management_invite", "message_content": "Changed"}]}`
					postOutsideTerraform(t, m.URL+userMgmtPath, drift)
				},
				Config: config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "from_address",
						"noreply@example.com"),
					resource.TestCheckResourceAttr(address, "subject", "Welcome"),
					resource.TestCheckResourceAttr(address, "url_ttl", "3600"),
					resource.TestCheckResourceAttr(address, "messages.user_management_invite",
						"Join"),
				),
			},
		},
	})
}

// TestEmailTemplateUnknownTypeRejectedAtPlan checks that a template type the API
// does not define fails validation before the provider sends a request.
func TestEmailTemplateUnknownTypeRejectedAtPlan(t *testing.T) {
	mockpermit.New(t)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		Steps: []resource.TestStep{
			{
				Config: `
resource "permitio_email_template" "this" {
  template_type = "made_up"
  from_address  = "noreply@example.com"
  redirect_to   = "https://app.example.com"
  url_ttl       = "3600"
  subject       = "Welcome"
  messages      = { test_email = "Hi" }
}
`,
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`template_type value must be one of`),
			},
		},
	})
}

// TestEmailTemplateUnknownMessageKeyRejectedAtPlan checks that a message key the API
// does not define fails validation.
func TestEmailTemplateUnknownMessageKeyRejectedAtPlan(t *testing.T) {
	mockpermit.New(t)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		Steps: []resource.TestStep{
			{
				Config: `
resource "permitio_email_template" "this" {
  template_type = "user_management"
  from_address  = "noreply@example.com"
  redirect_to   = "https://app.example.com"
  url_ttl       = "3600"
  subject       = "Welcome"
  messages      = { made_up_key = "Hi" }
}
`,
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`value must be one of`),
			},
		},
	})
}

// TestEmailTemplateCreateErrorSetsNoState checks that a 4xx on the update the
// create sends surfaces a diagnostic and leaves nothing in state.
func TestEmailTemplateCreateErrorSetsNoState(t *testing.T) {
	m := mockpermit.New(t, mockpermit.EmailTemplates)
	m.FailRequests(http.MethodPost, userMgmtPath, http.StatusBadRequest, 0)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config:      templateConfig("noreply@example.com", "Welcome", "Join"),
				ExpectError: regexp.MustCompile(`Failed creating email template`),
			},
		},
	})
}

// TestEmailTemplateDestroyIssuesNoDelete checks that destroying the resource sends
// no delete request: the API has no delete for a template.
func TestEmailTemplateDestroyIssuesNoDelete(t *testing.T) {
	m := mockpermit.New(t, mockpermit.EmailTemplates)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy: func(*terraform.State) error {
			if got := m.RequestsUnder(http.MethodDelete, templatesBase); len(got) != 0 {
				return fmt.Errorf("the destroy sent %d delete requests, want none", len(got))
			}
			if !m.EmailTemplateUpdated("user_management") {
				return fmt.Errorf("the destroy removed the template from Permit")
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: templateConfig("noreply@example.com", "Welcome", "Join"),
			},
		},
	})
}

// postOutsideTerraform sends a POST to the mock with the API key, as a change made
// outside Terraform would, and fails the test unless it succeeds.
func postOutsideTerraform(t *testing.T, url, body string) {
	t.Helper()
	request, err := http.NewRequest(http.MethodPost, url, strings.NewReader(body))
	if err != nil {
		t.Fatalf("building the out-of-band request: %v", err)
	}
	request.Header.Set("Authorization", "Bearer "+mockpermit.APIKey)
	request.Header.Set("Content-Type", "application/json")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("changing the template outside Terraform: %v", err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("changing the template outside Terraform: status %s", response.Status)
	}
}

// TestEmailTemplateNamesWhatPermitChanged checks that a subject or message that
// Permit stores in another form, as it does when it escapes the HTML characters of a
// subject and removes the html and body tags of a message, fails the apply with an
// error that names what Permit stored, and leaves no state, instead of Terraform's
// "inconsistent result after apply".
func TestEmailTemplateNamesWhatPermitChanged(t *testing.T) {
	tests := []struct {
		name    string
		subject string
		invite  string
		want    string
	}{
		{"message with document tags", "Welcome", "<html><body><p>Join</p></body></html>",
			`Permit changed the message user_management_invite[\s\S]*stored as "<p>Join</p>"`},
		{"subject with an ampersand", "Terms & Conditions", "<p>Join</p>",
			`Permit changed the subject[\s\S]*stored as "Terms &amp; Conditions"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mockpermit.New(t, mockpermit.EmailTemplates)
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: providerFactories,
				Steps: []resource.TestStep{{
					Config:      templateConfig("noreply@example.com", tt.subject, tt.invite),
					ExpectError: regexp.MustCompile(tt.want),
				}},
			})
		})
	}
}

// TestEmailTemplateKeepsMarkupPermitStoresAsGiven checks that a message of markup
// that Permit keeps, and a subject with no HTML characters, apply and plan no change.
func TestEmailTemplateKeepsMarkupPermitStoresAsGiven(t *testing.T) {
	mockpermit.New(t, mockpermit.EmailTemplates)
	config := templateConfig("noreply@example.com", "Welcome",
		`<p>Join <a href="{{ redirect_to }}">here</a></p>`)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		Steps: []resource.TestStep{
			{Config: config},
			{Config: config, PlanOnly: true},
		},
	})
}
