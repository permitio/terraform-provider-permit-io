# A read-only key of the staging environment for CI, through the
# organization-level key, which must be an admin key.
resource "permitio_api_key" "ci" {
  provider     = permitio.billing_staging
  name         = "ci-staging"
  object_type  = "env"
  project      = permitio_environment.billing_dev.project
  environment  = permitio_environment.billing_dev.key
  access_level = "read"
}

# A key of the organization, which takes no project or environment.
resource "permitio_api_key" "audit" {
  provider     = permitio.billing_staging
  object_type  = "org"
  access_level = "read"
}

# The key Permit made for the environment's PDPs.
data "permitio_environment_api_key" "billing_dev" {
  provider    = permitio.billing_staging
  project     = permitio_environment.billing_dev.project
  environment = permitio_environment.billing_dev.key
}

output "ci_api_key" {
  value     = permitio_api_key.ci.secret
  sensitive = true
}

output "billing_dev_pdp_api_key" {
  value     = data.permitio_environment_api_key.billing_dev.secret
  sensitive = true
}
