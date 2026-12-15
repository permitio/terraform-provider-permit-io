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

resource "permitio_group" "engineering" {
  key    = "engineering"
  tenant = permitio_tenant.acme.key
}

resource "permitio_user" "alice" {
  key   = "alice@example.com"
  email = "alice@example.com"
}

# Alice holds the member role of the engineering group in its tenant, and with it
# the roles assigned to the group. Setting group and user from the keys makes
# Terraform create both before the membership, and remove the membership before it
# destroys either.
resource "permitio_group_member" "alice_in_engineering" {
  group = permitio_group.engineering.key
  user  = permitio_user.alice.key
}
