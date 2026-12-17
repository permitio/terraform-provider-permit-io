terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

# Permit has no API to create or delete an email template: each environment already
# holds one template per type. Applying this resource updates the user_management
# template in place; destroying it only removes the template from Terraform state and
# leaves it in Permit unchanged.
resource "permitio_email_template" "user_management" {
  template_type = "user_management"
  from_address  = "no-reply@example.com"
  subject       = "You have been invited to Example"
  redirect_to   = "https://app.example.com/accept-invite"

  # How long the invite link stays valid, as a string the API accepts.
  url_ttl = "86400"

  # The user_management template sends one message, the invitation email. Keep the
  # {{ redirect_to }} variable: Permit replaces it with the invite link. Permit
  # sanitizes the HTML of a message when it stores it, so write the markup it keeps:
  # a message wrapped in html, head and body tags comes back without them, and the
  # apply fails.
  messages = {
    user_management_invite = "<p>You have been invited to Example.</p><p><a href=\"{{ redirect_to }}\">Accept your invitation</a></p>"
  }
}
