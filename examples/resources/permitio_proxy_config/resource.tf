terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

variable "billing_api_token" {
  description = "The token the Permit Proxy sends to the billing API."
  type        = string
  sensitive   = true
}

variable "ledger_api_key" {
  description = "The API key the Permit Proxy sends to the ledger API."
  type        = string
  sensitive   = true
}

# Creating the proxy config creates a missing resource, and adds to the resource
# each action and URL placeholder attribute its rules name that it lacks. Declare
# them here, and name the resource by reference so that Terraform creates it
# first.
resource "permitio_resource" "invoice" {
  key  = "invoice"
  name = "Invoice"
  actions = {
    read   = { name = "Read" }
    create = { name = "Create" }
  }
}

resource "permitio_proxy_config" "billing" {
  key            = "billing"
  name           = "Billing API"
  auth_mechanism = "Bearer"
  auth_secret = {
    bearer = var.billing_api_token
  }
  mapping_rules = [
    {
      url         = "https://billing.example.com/v1/invoices"
      http_method = "get"
      resource    = permitio_resource.invoice.key
      action      = "read"
    },
    {
      url         = "https://billing.example.com/v1/invoices"
      http_method = "post"
      resource    = permitio_resource.invoice.key
      action      = "create"
    },
    # A regex matches every invoice. A placeholder such as {invoice_id} in a url
    # would make Permit add an invoice_id attribute to the invoice resource, which
    # permitio_resource.invoice would then plan to remove.
    {
      url         = "^https://billing\\.example\\.com/v1/invoices/[0-9]+$"
      url_type    = "regex"
      http_method = "get"
      resource    = permitio_resource.invoice.key
      action      = "read"
    },
  ]
}

# Headers authentication sends each header of auth_secret.headers.
resource "permitio_proxy_config" "ledger" {
  key            = "ledger"
  name           = "Ledger API"
  auth_mechanism = "Headers"
  auth_secret = {
    headers = {
      "x-api-key" = var.ledger_api_key
    }
  }
  mapping_rules = [
    {
      url         = "https://ledger.example.com/v1/invoices"
      http_method = "get"
      resource    = permitio_resource.invoice.key
      action      = "read"
    },
  ]
}

# Group the mapping rules by application: build the list from a map of
# applications with a for expression and flatten(). The url and http_method pair
# of each rule must be unique across the whole list, not only within one
# application, or the plan fails. Removing an application from the map removes its
# rules from Permit.
locals {
  billing_api = "https://billing.example.com/v1"
  billing_applications = {
    customer_portal = [
      { url = "${local.billing_api}/invoices", http_method = "get", action = "read" },
    ]
    accounting = [
      { url = "${local.billing_api}/invoices", http_method = "post", action = "create" },
      { url = "${local.billing_api}/invoices/export", http_method = "get", action = "read" },
    ]
  }
}

resource "permitio_proxy_config" "billing_applications" {
  key            = "billing_applications"
  name           = "Billing API for all applications"
  auth_mechanism = "Bearer"
  auth_secret = {
    bearer = var.billing_api_token
  }
  mapping_rules = flatten([
    for application, rules in local.billing_applications : [
      for rule in rules : {
        url         = rule.url
        http_method = rule.http_method
        resource    = permitio_resource.invoice.key
        action      = rule.action
      }
    ]
  ])
}

# Or give each application its own proxy config with for_each. Each proxy config
# holds only its application's rules, so a pair needs to be unique only within
# one application.
resource "permitio_proxy_config" "billing_per_application" {
  for_each       = local.billing_applications
  key            = "billing_${each.key}"
  name           = "Billing API for ${each.key}"
  auth_mechanism = "Bearer"
  auth_secret = {
    bearer = var.billing_api_token
  }
  mapping_rules = [
    for rule in each.value : {
      url         = rule.url
      http_method = rule.http_method
      resource    = permitio_resource.invoice.key
      action      = rule.action
    }
  ]
}
