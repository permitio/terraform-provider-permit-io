terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

# attributes is one JSON object of attribute values, not a list of them.
resource "permitio_user" "deploy_bot" {
  key        = "deploy-bot@example.com"
  attributes = jsonencode([{ department = "platform" }])
}
