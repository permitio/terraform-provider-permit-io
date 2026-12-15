terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

resource "permitio_environment" "staging" {
  key  = "staging"
  name = "Staging"
}

# The API key that Permit made for the environment, such as for the PDP that
# serves it. Without project, the environment is in the provider's project.
data "permitio_environment_api_key" "staging" {
  environment = permitio_environment.staging.key
}

output "staging_pdp_api_key" {
  value     = data.permitio_environment_api_key.staging.secret
  sensitive = true
}
