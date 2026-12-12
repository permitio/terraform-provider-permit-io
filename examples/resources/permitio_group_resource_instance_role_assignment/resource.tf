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
    read = { name = "Read" }
  }
}

resource "permitio_role" "document_viewer" {
  key         = "viewer"
  name        = "Viewer"
  resource    = permitio_resource.document.key
  permissions = ["read"]
}

resource "permitio_tenant" "acme" {
  key  = "acme"
  name = "Acme"
}

resource "permitio_resource_instance" "quarterly_report" {
  key      = "quarterly-report"
  resource = permitio_resource.document.key
  tenant   = permitio_tenant.acme.key
}

resource "permitio_group" "finance" {
  key    = "finance"
  tenant = permitio_tenant.acme.key
}

# Every member of the finance group can view this one document. Setting group from
# the group's key makes Terraform create the group before the assignment and
# remove the assignment before it destroys the group.
resource "permitio_group_resource_instance_role_assignment" "finance_views_quarterly_report" {
  group             = permitio_group.finance.key
  role              = permitio_role.document_viewer.key
  resource          = permitio_resource.document.key
  resource_instance = permitio_resource_instance.quarterly_report.key
  tenant            = permitio_tenant.acme.key
}
