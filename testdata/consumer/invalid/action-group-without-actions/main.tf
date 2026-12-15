terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

# An action group lists its actions; write [] for a group without any.
resource "permitio_resource_action_group" "editors" {
  resource = "document"
  key      = "editors"
  name     = "Editors"
}
