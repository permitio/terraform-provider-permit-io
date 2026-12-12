terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

# Permit creates a group only in a tenant.
resource "permitio_group" "engineering" {
  key = "engineering"
}
