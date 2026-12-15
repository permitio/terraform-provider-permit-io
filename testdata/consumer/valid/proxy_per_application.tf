# Mapping rules grouped by application. One proxy config takes the rules of every
# application, built with a for expression and flatten(): validate knows the local
# map, so it checks that each url and http_method pair is unique across all
# applications. Another proxy config per application, with for_each, takes them
# from a variable that validate holds as unknown.
locals {
  documents_api = "https://documents.example.com/v1"
  document_applications = {
    editor = [
      { url = "${local.documents_api}/documents", http_method = "get", action = "read" },
      { url = "${local.documents_api}/documents", http_method = "put", action = "write" },
    ]
    viewer = [
      { url = "${local.documents_api}/documents/preview", http_method = "get", action = "read" },
    ]
  }
}

variable "documents_api_token" {
  description = "Token the Permit proxy sends to the documents API."
  type        = string
  sensitive   = true
}

resource "permitio_proxy_config" "documents" {
  key            = "documents"
  name           = "Documents API"
  auth_mechanism = "Bearer"
  auth_secret = {
    bearer = var.documents_api_token
  }
  mapping_rules = flatten([
    for application, rules in local.document_applications : [
      for rule in rules : {
        url         = rule.url
        http_method = rule.http_method
        resource    = permitio_resource.document.key
        action      = rule.action
      }
    ]
  ])
}

variable "document_application_routes" {
  description = "The routes of each application, by application name."
  type = map(list(object({
    url         = string
    http_method = string
    action      = string
  })))
}

resource "permitio_proxy_config" "documents_per_application" {
  for_each       = var.document_application_routes
  key            = "documents_${each.key}"
  name           = "Documents API for ${each.key}"
  auth_mechanism = "Bearer"
  auth_secret = {
    bearer = var.documents_api_token
  }
  mapping_rules = [
    for route in each.value : {
      url         = route.url
      http_method = route.http_method
      resource    = permitio_resource.document.key
      action      = route.action
    }
  ]
}
