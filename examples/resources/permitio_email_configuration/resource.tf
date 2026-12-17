terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

variable "smtp_password" {
  description = "The password Permit authenticates to the SMTP server with."
  type        = string
  sensitive   = true
}

variable "mailgun_api_key" {
  description = "The Mailgun API key Permit sends email with."
  type        = string
  sensitive   = true
}

# An SMTP email configuration for the production environment of the billing
# project. The password is sensitive and write-only: Permit returns it masked, so
# the state keeps the value last applied, and a change made to it outside
# Terraform is not detected. Take it from a variable marked sensitive rather than
# writing it in the configuration.
resource "permitio_email_configuration" "production_smtp" {
  project_id          = "billing"
  environment_id      = "production"
  email_provider_type = "smtp"
  smtp = {
    host         = "smtp.example.com"
    port         = 587
    username     = "permit@example.com"
    password     = var.smtp_password
    from_address = "no-reply@example.com"
  }
}

# A Mailgun email configuration for the staging environment of the same project.
# An environment has one email configuration, so each environment gets its own
# resource. The api_key is sensitive and write-only, like the SMTP password.
resource "permitio_email_configuration" "staging_mailgun" {
  project_id          = "billing"
  environment_id      = "staging"
  email_provider_type = "mailgun"
  mailgun = {
    api_key      = var.mailgun_api_key
    domain       = "mg.example.com"
    region       = "us"
    from_address = "no-reply@example.com"
  }
}
