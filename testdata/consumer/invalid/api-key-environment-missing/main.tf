terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

# A key of an environment names the environment as well as its project.
resource "permitio_api_key" "pdp" {
  object_type  = "env"
  project      = "billing"
  access_level = "read"
}
