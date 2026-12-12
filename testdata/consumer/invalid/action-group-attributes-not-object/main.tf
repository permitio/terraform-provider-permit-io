terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

# attributes is one JSON object, not a string.
resource "permitio_resource_action_group" "editors" {
  resource   = "document"
  key        = "editors"
  name       = "Editors"
  actions    = ["read", "write"]
  attributes = jsonencode("gold")
}
