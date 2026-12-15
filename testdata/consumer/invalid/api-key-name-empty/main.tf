terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

# name is optional, but an empty string is not a name. Leave it out instead.
resource "permitio_api_key" "audit" {
  name         = ""
  object_type  = "org"
  access_level = "read"
}
