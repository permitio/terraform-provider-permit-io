terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

# A key holds letters, digits, - and _, not spaces.
resource "permitio_elements_config" "users" {
  key           = "user management"
  name          = "Users"
  elements_type = "user_management"
}
