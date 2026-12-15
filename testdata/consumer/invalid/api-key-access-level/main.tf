terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

# access_level is admin, write or read; Permit's no_access is not an API key level.
resource "permitio_api_key" "ci" {
  object_type  = "org"
  access_level = "no_access"
}
