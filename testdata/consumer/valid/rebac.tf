resource "permitio_role" "folder_owner" {
  key         = "owner"
  name        = "Owner"
  resource    = permitio_resource.folder.key
  permissions = ["list"]
}

resource "permitio_role" "document_editor" {
  key         = "editor"
  name        = "Editor"
  description = "Reads and writes the document"
  resource    = permitio_resource.document.key
  permissions = ["read", "write"]
}

# A resource role grants an action group of its resource by the group's key.
resource "permitio_role" "document_reviewer" {
  key         = "reviewer"
  name        = "Reviewer"
  resource    = permitio_resource.document.key
  permissions = ["read", permitio_resource_action_group.reviewers.key]
}

resource "permitio_relation" "parent" {
  key              = "parent"
  name             = "Parent"
  description      = "The folder that holds the document"
  subject_resource = permitio_resource.folder.key
  object_resource  = permitio_resource.document.key
}

# Owners of a folder edit every document in it.
resource "permitio_role_derivation" "owner_edits_documents" {
  role        = permitio_role.folder_owner.key
  on_resource = permitio_resource.folder.key
  to_role     = permitio_role.document_editor.key
  resource    = permitio_resource.document.key
  linked_by   = permitio_relation.parent.key
}

# Folder owners do not edit a document on which they have a role of their own.
resource "permitio_role_derivation_conditions" "document_editors" {
  resource                  = permitio_resource.document.key
  role                      = permitio_role.document_editor.key
  no_direct_roles_on_object = true

  depends_on = [permitio_role_derivation.owner_edits_documents]
}
