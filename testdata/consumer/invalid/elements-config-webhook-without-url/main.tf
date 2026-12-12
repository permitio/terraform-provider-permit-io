terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

# A webhook needs the URL Permit calls.
resource "permitio_elements_config" "users" {
  key           = "users"
  name          = "Users"
  elements_type = "user_management"
  webhook       = { bearer_token = "example" }
}
