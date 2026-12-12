terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

# A key of a project belongs to no environment.
resource "permitio_api_key" "deploy" {
  object_type  = "project"
  project      = "billing"
  environment  = "staging"
  access_level = "write"
}
