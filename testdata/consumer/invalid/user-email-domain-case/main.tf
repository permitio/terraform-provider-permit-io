terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

# Permit stores an email with its domain in lowercase, so the email is written so.
resource "permitio_user" "deploy_bot" {
  key   = "deploy-bot"
  email = "Deploy.Bot@Example.com"
}
