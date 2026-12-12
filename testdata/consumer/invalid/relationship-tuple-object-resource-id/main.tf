terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

# A tuple names each instance's resource by key; a resource ID never matches what
# Permit returns, so a UUID there fails validation.
resource "permitio_relationship_tuple" "policies_holds_handbook" {
  subject  = "folder:policies"
  relation = "parent"
  object   = "4f6c1e2a7b3d4c5e9f8a1b2c3d4e5f60:handbook"
}
