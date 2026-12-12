terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

# An environment-level API key in the PERMITIO_API_KEY environment variable: the
# provider manages the key's environment.
provider "permitio" {}

resource "permitio_tenant" "acme" {
  key  = "acme"
  name = "Acme"
}

resource "permitio_resource" "document" {
  key  = "document"
  name = "Document"
  actions = {
    read  = { name = "Read" }
    write = { name = "Write" }
  }
}

resource "permitio_role" "document_editor" {
  key         = "editor"
  name        = "Editor"
  resource    = permitio_resource.document.key
  permissions = ["read", "write"]
}

resource "permitio_resource_instance" "roadmap" {
  key      = "roadmap"
  resource = permitio_resource.document.key
  tenant   = permitio_tenant.acme.key
}

resource "permitio_user" "alice" {
  key        = "alice@example.com"
  email      = "alice@example.com"
  first_name = "Alice"
}

resource "permitio_user" "bob" {
  key        = "bob@example.com"
  email      = "bob@example.com"
  first_name = "Bob"
}

resource "permitio_group" "engineering" {
  key    = "engineering"
  tenant = permitio_tenant.acme.key
}

resource "permitio_group" "platform" {
  key    = "platform"
  tenant = permitio_tenant.acme.key
}

resource "permitio_group_member" "alice_in_engineering" {
  group = permitio_group.engineering.key
  user  = permitio_user.alice.key
}

resource "permitio_group_member" "bob_in_platform" {
  group = permitio_group.platform.key
  user  = permitio_user.bob.key
}

# Permit makes the members of engineering members of platform, so Alice gets the
# roles assigned to platform too.
resource "permitio_group_nesting" "engineering_in_platform" {
  parent_group = permitio_group.engineering.key
  child_group  = permitio_group.platform.key
}

# Every member of platform, Alice and Bob, can edit the roadmap document.
resource "permitio_group_resource_instance_role_assignment" "platform_edits_roadmap" {
  group             = permitio_group.platform.key
  role              = permitio_role.document_editor.key
  resource          = permitio_resource.document.key
  resource_instance = permitio_resource_instance.roadmap.key
  tenant            = permitio_tenant.acme.key
}
