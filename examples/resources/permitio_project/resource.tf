terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

# Creating a project needs an organization-level API key, set here or in the
# PERMITIO_API_KEY environment variable.
provider "permitio" {}

# The provider creates the project without environments.
resource "permitio_project" "billing" {
  key           = "billing"
  name          = "Billing"
  description   = "Invoices and payments"
  urn_namespace = "billing"

  # Destroying a project deletes every environment in it and everything in
  # them. Remove this setting before you destroy the project on purpose.
  lifecycle {
    prevent_destroy = true
  }
}

# Each environment of the project is a permitio_environment.
resource "permitio_environment" "billing_production" {
  project = permitio_project.billing.key
  key     = "production"
  name    = "Production"

  lifecycle {
    prevent_destroy = true
  }
}
