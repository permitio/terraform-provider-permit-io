terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

# A URN namespace starts with at least two lower-case letters, digits or -.
resource "permitio_project" "billing" {
  key           = "billing"
  name          = "Billing"
  urn_namespace = "Billing"
}
