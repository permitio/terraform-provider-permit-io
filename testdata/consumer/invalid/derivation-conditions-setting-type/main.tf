terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

# no_direct_roles_on_object is a boolean: true or false, not a word.
resource "permitio_role_derivation_conditions" "file_editors" {
  resource                  = "file"
  role                      = "editor"
  no_direct_roles_on_object = "yes"
}
