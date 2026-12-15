terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

# With is_role, user_set takes a role key; a role ID fails validation.
resource "permitio_condition_set_rule" "editors_read_drafts" {
  user_set     = "4f6c1e2a7b3d4c5e9f8a1b2c3d4e5f60"
  is_role      = true
  permission   = "document:read"
  resource_set = "drafts"
}
