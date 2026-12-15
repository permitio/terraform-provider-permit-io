terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

resource "permitio_resource" "document" {
  key  = "document"
  name = "Document"
  actions = {
    read   = { name = "Read" }
    write  = { name = "Write" }
    delete = { name = "Delete" }
  }
}

# A top-level role grants permissions as resource_key:action_key. Building them
# from the resource's key makes Terraform create the resource first.
resource "permitio_role" "editor" {
  key         = "editor"
  name        = "Editor"
  description = "Reads and writes documents"
  permissions = [
    "${permitio_resource.document.key}:read",
    "${permitio_resource.document.key}:write",
  ]
}

# An admin has the editor's permissions and can also delete documents. Its
# attributes are a JSON object that policies can read.
resource "permitio_role" "admin" {
  key         = "admin"
  name        = "Admin"
  permissions = ["${permitio_resource.document.key}:delete"]
  extends     = [permitio_role.editor.key]
  attributes  = jsonencode({ tier = "gold", max_documents = 500 })
}

# A resource role belongs to one resource and grants its action keys. It can also
# grant an action group of the resource, such as a permitio_resource_action_group,
# by the group's key. The list is the role's full set: an apply removes any
# permission or action group granted outside Terraform that the list leaves out.
resource "permitio_role" "document_owner" {
  key         = "owner"
  name        = "Owner"
  resource    = permitio_resource.document.key
  permissions = ["read", "write", "delete"]
}
