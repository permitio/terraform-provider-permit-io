terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

# A key of a project names the project.
resource "permitio_api_key" "deploy" {
  object_type  = "project"
  access_level = "write"
}
