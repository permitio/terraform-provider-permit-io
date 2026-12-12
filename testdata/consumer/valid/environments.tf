# An environment for each stage, in the provider's project, kept from being
# destroyed with everything in it.
resource "permitio_environment" "staging" {
  key                = "staging"
  name               = "Staging"
  description        = "Deployed before production"
  custom_branch_name = "staging"

  lifecycle {
    prevent_destroy = true
  }
}

# An environment of a project named by key, through the organization-level key.
resource "permitio_environment" "billing_dev" {
  provider = permitio.billing_staging
  project  = "billing"
  key      = "dev"
  name     = "Development"
}
