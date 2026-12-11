# A proxy config as a module builds it: the whole auth_secret comes from a
# variable, and for expressions over a variable and another resource build the
# mapping rules. validate holds all three as unknown values.
variable "archive_secret" {
  description = "Basic credentials the Permit proxy sends to the archive API."
  type        = object({ basic = string })
  sensitive   = true
}

variable "archive_paths" {
  description = "Paths of the archive API that return documents."
  type        = list(string)
}

resource "permitio_proxy_config" "archive" {
  key            = "archive"
  name           = "Archive API"
  auth_mechanism = "Basic"
  auth_secret    = var.archive_secret
  mapping_rules = concat(
    [for route in var.archive_paths : {
      url         = "https://archive.example.com/${route}"
      http_method = "get"
      resource    = permitio_resource.document.key
      action      = "read"
    }],
    [for action in keys(permitio_resource.document.actions) : {
      url         = "https://archive.example.com/documents/${action}"
      http_method = "post"
      resource    = permitio_resource.document.key
      action      = action
    }],
  )
}
