terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

# A membership names both the group and the user.
resource "permitio_group_member" "engineering" {
  group = "engineering"
}
