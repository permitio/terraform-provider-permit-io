terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

# The conditions name their role by key; a role ID fails validation.
resource "permitio_role_derivation_conditions" "file_editors" {
  resource                  = "file"
  role                      = "4f6c1e2a7b3d4c5e9f8a1b2c3d4e5f60"
  no_direct_roles_on_object = true
}
