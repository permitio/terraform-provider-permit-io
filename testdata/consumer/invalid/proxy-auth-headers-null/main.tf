terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

# A header of auth_secret.headers needs a value. The values are known, not
# variables, because the check skips unknown values. Terraform 1.17 reports the
# error on the header, Terraform 1.5 and OpenTofu on the block.
resource "permitio_proxy_config" "reports" {
  key            = "reports"
  name           = "Reports API"
  auth_mechanism = "Headers"
  auth_secret = {
    headers = {
      "x-api-key" = "example-key"
      "x-tenant"  = null
    }
  }
  mapping_rules = [
    {
      url         = "https://reports.example.com/documents"
      http_method = "get"
      resource    = "document"
      action      = "read"
    },
  ]
}
