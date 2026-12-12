terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

# A project-level API key with the admin access level in the PERMITIO_API_KEY
# environment variable. Without environment, the provider manages the key's
# project: its environments, API keys and policy repositories, but no object
# inside an environment.
provider "permitio" {}

resource "permitio_environment" "staging" {
  key         = "staging"
  name        = "Staging"
  description = "Deployed from the main branch before production"

  # Destroying an environment deletes everything in it. Remove this setting
  # before you destroy the environment on purpose.
  lifecycle {
    prevent_destroy = true
  }
}

# The API key that Permit made for the environment, for the PDPs that serve it.
data "permitio_environment_api_key" "staging" {
  environment = permitio_environment.staging.key
}

# A read-only key of the environment for a CI job that checks permissions.
resource "permitio_api_key" "staging_ci" {
  name         = "ci-staging"
  object_type  = "env"
  project      = permitio_environment.staging.project
  environment  = permitio_environment.staging.key
  access_level = "read"
}

output "staging_pdp_api_key" {
  value     = data.permitio_environment_api_key.staging.secret
  sensitive = true
}

output "staging_ci_api_key" {
  value     = permitio_api_key.staging_ci.secret
  sensitive = true
}

# A second configuration of the provider, with the same key, manages the objects
# in one environment of the project. The provider reads that environment when it
# starts, so it must exist before the plan, as one made in the Permit UI does.
provider "permitio" {
  alias       = "production"
  environment = "production"
}

resource "permitio_tenant" "acme" {
  provider = permitio.production
  key      = "acme"
  name     = "Acme"
}
