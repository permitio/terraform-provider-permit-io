terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

# A nesting names both the parent and the child group.
resource "permitio_group_nesting" "engineering" {
  parent_group = "engineering"
}
