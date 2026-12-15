terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

# project takes the key or ID of a project; an empty string is not one.
resource "permitio_api_key" "deploy" {
  name         = "billing-deploy"
  object_type  = "project"
  project      = ""
  access_level = "write"
}
