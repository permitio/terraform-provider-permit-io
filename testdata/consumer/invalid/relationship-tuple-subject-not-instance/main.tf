terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

# A tuple names each instance as resource_key:instance_key, not by its key alone.
resource "permitio_relationship_tuple" "policies_holds_handbook" {
  subject  = "policies"
  relation = "parent"
  object   = "document:handbook"
}
