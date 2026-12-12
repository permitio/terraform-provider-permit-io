terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

# elements_type names one of the Elements components.
resource "permitio_elements_config" "users" {
  key           = "users"
  name          = "Users"
  elements_type = "login"
}
