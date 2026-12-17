terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

# Tenant attributes are defined on the built-in `__tenant` resource. Use them in
# ABAC condition sets to write rules over the tenant a request belongs to, such as
# allowing access only to tenants on the enterprise tier.
resource "permitio_tenant_attribute" "tier" {
  key         = "tier"
  type        = "string"
  description = "The subscription tier of the tenant"
}
