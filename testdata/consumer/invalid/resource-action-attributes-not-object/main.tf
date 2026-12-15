terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

# The attributes of an action are one JSON object, not a string.
resource "permitio_resource" "document" {
  key  = "document"
  name = "Document"
  actions = {
    delete = {
      name       = "Delete"
      attributes = jsonencode("high")
    }
  }
}
