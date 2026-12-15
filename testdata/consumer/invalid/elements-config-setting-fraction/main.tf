terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

# Permit stores whole numbers only.
resource "permitio_elements_config" "users" {
  key           = "users"
  name          = "Users"
  elements_type = "user_management"
  settings      = jsonencode({ ratio = 0.5 })
}
