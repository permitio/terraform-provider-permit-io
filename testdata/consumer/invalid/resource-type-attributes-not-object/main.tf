terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

# type_attributes is one JSON object of key and value pairs, not a list of them.
resource "permitio_resource" "document" {
  key             = "document"
  name            = "Document"
  type_attributes = jsonencode([{ team = "docs" }])
  actions = {
    read = { name = "Read" }
  }
}
