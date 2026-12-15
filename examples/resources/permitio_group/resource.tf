terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

resource "permitio_tenant" "acme" {
  key  = "acme"
  name = "Acme"
}

# The resource type of the groups. Permit creates it when the first group needs
# it; declare it when the configuration manages it, and set resource_type from its
# key, so that Terraform creates it first. Permit adds the type's member role with
# the first group of the type and deletes it with the last.
resource "permitio_resource" "group" {
  key  = "group"
  name = "Group"
  actions = {
    view = { name = "View" }
  }
}

resource "permitio_group" "engineering" {
  key           = "engineering"
  tenant        = permitio_tenant.acme.key
  resource_type = permitio_resource.group.key
}
