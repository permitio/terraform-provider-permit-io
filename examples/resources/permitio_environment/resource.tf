terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

# Creating an environment needs a project-level or organization-level API key,
# set here or in the PERMITIO_API_KEY environment variable.
provider "permitio" {}

# Without project, the environment is in the provider's project: the project of a
# project-level key, or the one the provider's project argument names.
resource "permitio_environment" "staging" {
  key                = "staging"
  name               = "Staging"
  description        = "Deployed from the main branch before production"
  custom_branch_name = "staging"

  # Destroying an environment deletes everything in it. Remove this setting
  # before you destroy the environment on purpose.
  lifecycle {
    prevent_destroy = true
  }
}

# An environment of another project, named by key. With an organization-level
# key and no project in the provider, project is required.
resource "permitio_environment" "billing_dev" {
  project = "billing"
  key     = "dev"
  name    = "Development"
}
