terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

resource "permitio_tenant" "acme" {
  key  = "acme"
  name = "Acme"
}

resource "permitio_group" "engineering" {
  key    = "engineering"
  tenant = permitio_tenant.acme.key
}

resource "permitio_group" "platform" {
  key    = "platform"
  tenant = permitio_tenant.acme.key
}

# Permit makes the members of engineering members of platform, so they get the
# roles assigned to platform.
resource "permitio_group_nesting" "engineering_platform" {
  parent_group = permitio_group.engineering.key
  child_group  = permitio_group.platform.key
}
