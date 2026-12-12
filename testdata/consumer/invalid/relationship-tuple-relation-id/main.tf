terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

# A tuple names its relation by key; a relation ID never matches what Permit
# returns, so a UUID there fails validation.
resource "permitio_relationship_tuple" "policies_holds_handbook" {
  subject  = "folder:policies"
  relation = "4f6c1e2a7b3d4c5e9f8a1b2c3d4e5f60"
  object   = "document:handbook"
}
