resource "permitio_resource" "document" {
  key         = "document"
  name        = "Document"
  description = "A document in the knowledge base"
  actions = {
    read  = { name = "Read" }
    write = { name = "Write" }
    delete = {
      name        = "Delete"
      description = "Delete the document"
      attributes  = jsonencode({ risk = "high", audited = true })
    }
  }
  attributes = {
    title = {
      type        = "string"
      description = "The document's title"
    }
    published = { type = "bool" }
    author = {
      type        = "object"
      description = "Who wrote the document"
    }
    revisions = { type = "object_array" }
  }
  type_attributes = jsonencode({ team = "docs", labels = ["internal"] })
}

resource "permitio_resource" "folder" {
  key  = "folder"
  name = "Folder"
  actions = {
    list = { name = "List" }
  }
}

resource "permitio_role" "viewer" {
  key         = "viewer"
  name        = "Viewer"
  description = "Reads every document and lists every folder"
  permissions = ["document:read", "folder:list"]
  attributes  = jsonencode({ tier = "basic", seats = 50 })
  depends_on  = [permitio_resource.document, permitio_resource.folder]
}

resource "permitio_role" "writer" {
  key         = "writer"
  name        = "Writer"
  permissions = ["document:write"]
  extends     = [permitio_role.viewer.key]
  depends_on  = [permitio_resource.document]
}

# A group of the document's actions, which roles grant by its key.
resource "permitio_resource_action_group" "reviewers" {
  resource    = permitio_resource.document.key
  key         = "reviewers"
  name        = "Reviewers"
  description = "Read and comment on documents"
  actions     = ["read"]
  attributes  = jsonencode({ team = "review" })
}

# A top-level role grants an action group as resource_key:group_key.
resource "permitio_role" "auditor" {
  key  = "auditor"
  name = "Auditor"
  permissions = [
    "document:read",
    "${permitio_resource.document.key}:${permitio_resource_action_group.reviewers.key}",
  ]
}

resource "permitio_user_attribute" "department" {
  key         = "department"
  type        = "string"
  description = "The department the user works in"
}

resource "permitio_user_attribute" "address" {
  key  = "address"
  type = "object"
}

# An embedded user management component, with the level each role sees it at.
resource "permitio_elements_config" "user_management" {
  key           = "user-management"
  name          = "User management"
  elements_type = "user_management"
  settings      = jsonencode({ configureType = "RBAC", showUserEmail = true })
  roles_to_levels = {
    LEVEL_1 = [permitio_role.auditor.key]
    HIDDEN  = [permitio_role.viewer.key]
  }
  webhook = {
    url          = "https://example.com/elements"
    bearer_token = "example-token"
  }
}
