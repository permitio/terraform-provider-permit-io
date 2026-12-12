terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

# roles_to_levels takes role keys, not IDs.
resource "permitio_elements_config" "users" {
  key             = "users"
  name            = "Users"
  elements_type   = "user_management"
  roles_to_levels = { LEVEL_1 = ["4f6c1e2a7b3d4c5e9f8a1b2c3d4e5f60"] }
}
