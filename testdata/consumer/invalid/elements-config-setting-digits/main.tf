terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

# Permit stores a string of digits as a number; write the number.
resource "permitio_elements_config" "users" {
  key           = "users"
  name          = "Users"
  elements_type = "user_management"
  settings      = jsonencode({ rows = "10" })
}
