terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

# A setting is a string, a whole number or a boolean, not an object.
resource "permitio_elements_config" "users" {
  key           = "users"
  name          = "Users"
  elements_type = "user_management"
  settings      = jsonencode({ theme = { color = "red" } })
}
