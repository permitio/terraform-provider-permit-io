terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

# A role is at one level at most.
resource "permitio_elements_config" "users" {
  key             = "users"
  name            = "Users"
  elements_type   = "user_management"
  roles_to_levels = { LEVEL_1 = ["admin"], LEVEL_2 = ["admin"] }
}
