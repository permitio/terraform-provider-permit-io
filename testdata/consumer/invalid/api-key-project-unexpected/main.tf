terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

# A key of the organization belongs to no project.
resource "permitio_api_key" "audit" {
  object_type  = "org"
  project      = "billing"
  access_level = "read"
}
