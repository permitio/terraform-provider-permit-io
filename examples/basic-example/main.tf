terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

# The provider reads its API key from the PERMITIO_API_KEY environment variable.
provider "permitio" {}


resource "permitio_resource" "document" {
  key         = "document"
  name        = "document"
  description = "a new document"
  actions = {
    "read" = {
      "name" = "read"
    }
    "write" = {
      "name" = "write"
    }
    "delete" = {
      "name"        = "delete"
      "description" = "delete a document"
    }
  }
  attributes = {
    "title" = {
      "description" = "the title of the document"
      "type"        = "string"
    }
  }
}

resource "permitio_role" "writer" {
  key         = "writer"
  name        = "writer"
  description = "a writer"
  permissions = ["document:read", "document:write", "document:delete"]
  depends_on = [
    permitio_resource.document
  ]
}
resource "permitio_role" "admin" {
  key         = "admin"
  name        = "admin"
  description = "a new admin"
  permissions = ["document:read", "document:write"]
  extends     = []
  depends_on = [
    permitio_resource.document,
    permitio_role.writer
  ]
}

resource "permitio_user_set" "privileged_users" {
  key  = "privileged_users"
  name = "Privileged Users"
  conditions = jsonencode({
    "allOf" : [
      {
        "allOf" : [
          {
            "subject.email" = {
              contains = "@admin.com"
            },
          }
        ]
      }
    ]
  })
}

resource "permitio_user_set" "unprivileged_users" {
  key  = "unprivileged_users"
  name = "Unprivileged Users"
  conditions = jsonencode({
    "allOf" : [
      {
        "allOf" : [
          {
            "subject.email" = {
              contains = "@user.com"
            },
          }
        ]
      }
    ]
  })
}

resource "permitio_resource_set" "secret_docs" {
  key      = "secret_docs"
  name     = "Secret Docs"
  resource = permitio_resource.document.key
  conditions = jsonencode({
    "allOf" : [
      {
        "allOf" : [
          {
            "resource.title" = {
              contains = "Rye"
            },
          }
        ]
      }
    ]
  })
}

resource "permitio_condition_set_rule" "allow_privileged_users_to_read_secret_docs" {
  user_set     = permitio_user_set.privileged_users.key
  resource_set = permitio_resource_set.secret_docs.key
  permission   = "document:read"
}

variable "documents_api_credentials" {
  description = "The user:password the Permit Proxy sends to the documents API."
  type        = string
  sensitive   = true
}

# The mapping rules use static URLs: a placeholder such as {document_id} in a url
# would make Permit add a document_id attribute to the document resource, which
# this configuration manages.
resource "permitio_proxy_config" "documents_api" {
  key            = "documents_api"
  name           = "Documents API"
  auth_mechanism = "Basic"
  auth_secret = {
    basic = var.documents_api_credentials
  }
  mapping_rules = [
    {
      url         = "https://example.com/documents"
      http_method = "get"
      resource    = permitio_resource.document.key
      action      = "read"
    },
    {
      url         = "https://example.com/documents"
      http_method = "post"
      resource    = permitio_resource.document.key
      action      = "write"
    },
    {
      url         = "https://example.com/documents/archive"
      http_method = "put"
      resource    = permitio_resource.document.key
      action      = "write"
      headers = {
        "x-archive" : "true"
      }
    },
    {
      url         = "https://example.com/documents/archive"
      http_method = "delete"
      resource    = permitio_resource.document.key
      action      = "delete"
    }
  ]
}

output "admin_role_key" {
  value = permitio_role.admin.key
}