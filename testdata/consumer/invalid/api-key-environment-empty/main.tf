terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

# environment takes the key or ID of an environment; an empty string is not one.
resource "permitio_api_key" "ci" {
  name         = "ci-staging"
  object_type  = "env"
  project      = "billing"
  environment  = ""
  access_level = "read"
}
