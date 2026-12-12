terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

# Creating an API key needs a provider API key with the admin access level whose
# scope covers the new key. The keys below include one of the organization, so
# the provider needs an organization-level admin key, set here or in the
# PERMITIO_API_KEY environment variable. The secret is stored in plain text in
# the state.
provider "permitio" {}

resource "permitio_environment" "staging" {
  project = "billing"
  key     = "staging"
  name    = "Staging"
}

# A read-only key of the environment, such as for a CI job that checks
# permissions. Changing any argument replaces the key, with a new secret, except
# a change between the key and the ID of the same project or environment.
resource "permitio_api_key" "ci" {
  name         = "ci-staging"
  object_type  = "env"
  project      = permitio_environment.staging.project
  environment  = permitio_environment.staging.key
  access_level = "read"
}

# A key of a project.
resource "permitio_api_key" "billing_deploy" {
  name         = "billing-deploy"
  object_type  = "project"
  project      = "billing"
  access_level = "write"
}

# A key of the organization of the provider's API key.
resource "permitio_api_key" "audit" {
  name         = "audit-reader"
  object_type  = "org"
  access_level = "read"
}

output "ci_api_key" {
  value     = permitio_api_key.ci.secret
  sensitive = true
}
