terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

# object_type is org, project or env.
resource "permitio_api_key" "ci" {
  object_type  = "team"
  access_level = "read"
}
