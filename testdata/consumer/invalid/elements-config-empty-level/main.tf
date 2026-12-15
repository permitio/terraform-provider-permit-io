terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

# A level lists at least one role; leave out a level without roles.
resource "permitio_elements_config" "users" {
  key             = "users"
  name            = "Users"
  elements_type   = "user_management"
  roles_to_levels = { LEVEL_1 = [] }
}
