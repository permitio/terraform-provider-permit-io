package email_templates_test

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
)

// TestEmailTemplateDataSourceRead reads an email template the mock serves through
// the permitio_email_template data source and checks every attribute it exports.
func TestEmailTemplateDataSourceRead(t *testing.T) {
	m := mockpermit.New(t, mockpermit.EmailTemplates)
	const dataAddress = "data.permitio_email_template.user_management"

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: `
resource "permitio_email_template" "this" {
  template_type = "user_management"
  from_address  = "noreply@example.com"
  redirect_to   = "https://app.example.com"
  url_ttl       = "3600"
  subject       = "Welcome"
  messages      = { user_management_invite = "Join" }
}

data "permitio_email_template" "user_management" {
  template_type = permitio_email_template.this.template_type
}
`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrPair(dataAddress, "id", address, "id"),
					resource.TestCheckResourceAttr(dataAddress, "organization_id",
						mockpermit.OrganizationID),
					resource.TestCheckResourceAttr(dataAddress, "project_id",
						mockpermit.ProjectID),
					resource.TestCheckResourceAttr(dataAddress, "environment_id",
						mockpermit.EnvironmentID),
					resource.TestCheckResourceAttr(dataAddress, "template_type",
						"user_management"),
					resource.TestCheckResourceAttr(dataAddress, "from_address",
						"noreply@example.com"),
					resource.TestCheckResourceAttr(dataAddress, "redirect_to",
						"https://app.example.com"),
					resource.TestCheckResourceAttr(dataAddress, "url_ttl", "3600"),
					resource.TestCheckResourceAttr(dataAddress, "subject", "Welcome"),
					resource.TestCheckResourceAttr(dataAddress,
						"messages.user_management_invite", "Join"),
				),
			},
		},
	})
}
