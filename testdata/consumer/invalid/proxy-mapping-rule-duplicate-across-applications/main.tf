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

# Two applications each route GET /documents. The rules of both end up in one
# mapping_rules list, where each url and http_method pair must be unique.
locals {
  report_applications = {
    dashboard = [
      { url = "https://reports.example.com/documents", http_method = "get", action = "read" },
    ]
    exporter = [
      { url = "https://reports.example.com/documents", http_method = "post", action = "create" },
      { url = "https://reports.example.com/documents", http_method = "get", action = "list" },
    ]
  }
}

resource "permitio_proxy_config" "reports" {
  key            = "reports"
  name           = "Reports API"
  auth_mechanism = "Bearer"
  auth_secret = {
    bearer = var.reports_api_token
  }
  mapping_rules = flatten([
    for application, rules in local.report_applications : [
      for rule in rules : {
        url         = rule.url
        http_method = rule.http_method
        resource    = "document"
        action      = rule.action
      }
    ]
  ])
}
