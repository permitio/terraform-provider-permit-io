terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

# settings is one JSON object, not a list.
resource "permitio_elements_config" "users" {
  key           = "users"
  name          = "Users"
  elements_type = "user_management"
  settings      = jsonencode(["RBAC"])
}
