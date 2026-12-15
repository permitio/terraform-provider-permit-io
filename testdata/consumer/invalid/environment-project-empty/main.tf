terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

# project takes the key or ID of a project; an empty string is not one. Leave it
# out for the provider's project.
resource "permitio_environment" "staging" {
  project = ""
  key     = "staging"
  name    = "Staging"
}
