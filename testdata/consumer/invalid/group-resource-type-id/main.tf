terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

# A group names its resource type by key; Permit returns the key, so a resource
# ID there fails validation.
resource "permitio_group" "engineering" {
  key           = "engineering"
  tenant        = "acme"
  resource_type = "4f6c1e2a7b3d4c5e9f8a1b2c3d4e5f60"
}
