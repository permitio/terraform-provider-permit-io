terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

# attributes is one JSON object of attribute values, not a list of them.
resource "permitio_tenant" "main" {
  key        = "main"
  name       = "Main"
  attributes = jsonencode([{ region = "eu" }])
}
