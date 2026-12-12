terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

# The levels are LEVEL_1 to LEVEL_4 and HIDDEN.
resource "permitio_elements_config" "users" {
  key             = "users"
  name            = "Users"
  elements_type   = "user_management"
  roles_to_levels = { LEVEL_5 = ["admin"] }
}
