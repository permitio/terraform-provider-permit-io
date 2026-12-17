terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

data "permitio_tenant_attribute" "tier" {
  key = "tier"
}

output "tier_attribute_type" {
  value = data.permitio_tenant_attribute.tier.type
}
