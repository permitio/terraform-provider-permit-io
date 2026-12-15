terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

# With is_resource, resource_set takes a resource key; a resource ID fails
# validation.
resource "permitio_condition_set_rule" "reviewers_read_documents" {
  user_set     = "reviewers"
  permission   = "document:read"
  resource_set = "4f6c1e2a-7b3d-4c5e-9f8a-1b2c3d4e5f60"
  is_resource  = true
}
