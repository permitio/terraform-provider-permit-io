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

# The actions an editor of a document needs, granted together.
resource "permitio_resource_action_group" "editors" {
  resource    = permitio_resource.document.key
  key         = "editors"
  name        = "Editors"
  description = "Read and change documents"
  actions     = ["read", "write"]
  attributes = jsonencode({
    tier = "standard"
  })

  # A role grants the group by its key, so a new key needs the new group before
  # the role can move to it and the old group can be deleted.
  lifecycle {
    create_before_destroy = true
  }
}

# A role of the document grants the group by its key. Referring to the group's
# key attribute makes Terraform create the group before the role, and remove the
# grant before it deletes the group, which Permit requires.
resource "permitio_role" "document_editor" {
  key         = "editor"
  name        = "Editor"
  resource    = permitio_resource.document.key
  permissions = [permitio_resource_action_group.editors.key]
}

# A top-level role grants the group as resource_key:group_key.
resource "permitio_role" "content_editor" {
  key  = "content-editor"
  name = "Content editor"
  permissions = [
    "${permitio_resource.document.key}:${permitio_resource_action_group.editors.key}",
  ]
}
