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
