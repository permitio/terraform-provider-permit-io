terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

# A service account that deploys releases.
resource "permitio_user" "deploy_bot" {
  key        = "deploy-bot@example.com"
  email      = "deploy-bot@example.com"
  first_name = "Deploy"
  last_name  = "Bot"
  attributes = jsonencode({
    department = "platform"
  })
}

resource "permitio_role" "deployer" {
  key         = "deployer"
  name        = "Deployer"
  permissions = []
}

resource "permitio_tenant" "acme" {
  key  = "acme"
  name = "Acme"
}

# Roles are assigned with a role assignment resource, not on the user. Setting
# user from the user's key makes Terraform create the user before the assignment.
# Destroying the user also removes its role assignments in Permit.
resource "permitio_role_assignment" "deploy_bot_deployer" {
  user   = permitio_user.deploy_bot.key
  role   = permitio_role.deployer.key
  tenant = permitio_tenant.acme.key
}
