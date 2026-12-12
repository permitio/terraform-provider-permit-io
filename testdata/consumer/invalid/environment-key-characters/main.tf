terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

# An environment key holds letters, digits, - and _, not dots.
resource "permitio_environment" "staging" {
  key  = "staging.eu"
  name = "Staging"
}
