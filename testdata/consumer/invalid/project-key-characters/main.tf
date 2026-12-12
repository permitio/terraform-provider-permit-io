terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

# A project key holds letters, digits, - and _, not dots.
resource "permitio_project" "billing" {
  key  = "billing.eu"
  name = "Billing"
}
