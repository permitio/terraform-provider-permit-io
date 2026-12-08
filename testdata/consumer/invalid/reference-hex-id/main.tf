terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

# The Permit API returns an ID as 32 hex digits, without dashes. A role
# assignment names its role by key, so an ID in that form fails validation too.
resource "permitio_role_assignment" "alice_admin" {
  user   = "alice"
  role   = "4f6c1e2a7b3d4c5e9f8a1b2c3d4e5f60"
  tenant = "acme"
}
