terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

resource "permitio_resource" "document" {
  key         = "document"
  name        = "Document"
  description = "A document in the document store"
  actions = {
    read = {
      name = "Read"
    }
    write = {
      name        = "Write"
      description = "Create or change a document"
    }
    delete = {
      name       = "Delete"
      attributes = jsonencode({ risk = "high" })
    }
  }
  attributes = {
    owner = {
      type        = "string"
      description = "The key of the user who owns the document"
    }
    classified = {
      type = "bool"
    }
    reviewer = {
      type        = "object"
      description = "The user who reviewed the document, with their team and role"
    }
    approvers = {
      type        = "object_array"
      description = "The users who approved the document, each with their role"
    }
  }
  # Key and value pairs of the document type itself, not of each document.
  type_attributes = jsonencode({ team = "docs", tier = "internal" })
}
