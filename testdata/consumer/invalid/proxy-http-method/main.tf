terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

variable "reports_api_token" {
  type      = string
  sensitive = true
}

# http_method is one of the API's methods in lower case. Terraform 1.17 reports
# the error on http_method, Terraform 1.5 and OpenTofu on the block.
resource "permitio_proxy_config" "reports" {
  key            = "reports"
  name           = "Reports API"
  auth_mechanism = "Bearer"
  auth_secret = {
    bearer = var.reports_api_token
  }
  mapping_rules = [
    {
      url         = "https://reports.example.com/documents"
      http_method = "GET"
      resource    = "document"
      action      = "read"
    },
  ]
}
