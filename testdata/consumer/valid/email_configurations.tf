# The email provider configuration of one environment, managed with an
# organization-level key that names the project and environment. The SMTP password
# comes from a sensitive variable, as a module would pass it; the provider never
# returns it, so it stays write-only.
variable "smtp_password" {
  description = "Password the Permit SMTP email provider authenticates with."
  type        = string
  sensitive   = true
}

resource "permitio_email_configuration" "transactional" {
  provider = permitio.billing_staging

  project_id          = "billing"
  environment_id      = "staging"
  email_provider_type = "smtp"
  smtp = {
    host         = "smtp.example.com"
    port         = 587
    username     = "notifications@example.com"
    password     = var.smtp_password
    from_address = "noreply@example.com"
  }
}
