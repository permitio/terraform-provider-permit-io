terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

# attributes is one JSON object of attribute values, not a list of them.
resource "permitio_role" "viewer" {
  key        = "viewer"
  name       = "Viewer"
  attributes = jsonencode([{ tier = "basic" }])
}
