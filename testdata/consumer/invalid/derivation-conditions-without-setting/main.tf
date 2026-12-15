terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

# The conditions of a derived role state no_direct_roles_on_object; there is no
# default to fall back on.
resource "permitio_role_derivation_conditions" "file_editors" {
  resource = "file"
  role     = "editor"
}
