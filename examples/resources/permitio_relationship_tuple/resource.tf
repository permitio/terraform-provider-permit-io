terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

resource "permitio_resource" "folder" {
  key  = "folder"
  name = "Folder"
  actions = {
    list = { name = "List" }
  }
}

resource "permitio_resource" "document" {
  key  = "document"
  name = "Document"
  actions = {
    read = { name = "Read" }
  }
}

# "folder is parent of document": the relation is defined on the document
# resource, the object, and points to the folder resource, the subject.
resource "permitio_relation" "parent" {
  key              = "parent"
  name             = "Parent"
  subject_resource = permitio_resource.folder.key
  object_resource  = permitio_resource.document.key
}

resource "permitio_tenant" "acme" {
  key  = "acme"
  name = "Acme"
}

resource "permitio_resource_instance" "reports" {
  key      = "reports"
  resource = permitio_resource.folder.key
  tenant   = permitio_tenant.acme.key
}

resource "permitio_resource_instance" "summary" {
  key      = "q3-summary"
  resource = permitio_resource.document.key
  tenant   = permitio_tenant.acme.key
}

# The reports folder is the parent of the Q3 summary. A role derivation linked by
# the parent relation, such as the one in the permitio_role_derivation example,
# then gives the managers of the folder their role on the document. The tuple
# takes the tenant of its instances.
resource "permitio_relationship_tuple" "reports_holds_summary" {
  subject  = "${permitio_resource.folder.key}:${permitio_resource_instance.reports.key}"
  relation = permitio_relation.parent.key
  object   = "${permitio_resource.document.key}:${permitio_resource_instance.summary.key}"
}
