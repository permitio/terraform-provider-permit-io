# An email template of the environment, updated in place, and a lookup of another
# one. The API has no create or delete for templates, so destroy only forgets it.
resource "permitio_email_template" "invitation" {
  template_type = "user_management"
  from_address  = "no-reply@example.com"
  subject       = "You have been invited"
  redirect_to   = "https://app.example.com/accept-invite"
  url_ttl       = "86400"

  messages = {
    user_management_invite = "<p><a href=\"{{ redirect_to }}\">Accept your invitation</a></p>"
  }
}

data "permitio_email_template" "approval_flows" {
  template_type = "approval_flows"
}

output "approval_flows_subject" {
  value = data.permitio_email_template.approval_flows.subject
}
