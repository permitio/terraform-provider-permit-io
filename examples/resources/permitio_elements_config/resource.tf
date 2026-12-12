terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

resource "permitio_role" "admin" {
  key  = "admin"
  name = "Admin"
}

resource "permitio_role" "viewer" {
  key  = "viewer"
  name = "Viewer"
}

variable "user_management_webhook_token" {
  type      = string
  sensitive = true
}

# A user management component: admins see it at the first level, viewers at the
# second. A role left out of roles_to_levels has no level in the component.
resource "permitio_elements_config" "user_management" {
  key           = "user-management"
  name          = "User management"
  elements_type = "user_management"
  settings = jsonencode({
    configureType = "RBAC"
  })
  email_notifications = true
  roles_to_levels = {
    LEVEL_1 = [permitio_role.admin.key]
    LEVEL_2 = [permitio_role.viewer.key]
  }

  # Permit never returns the bearer token, so Terraform keeps the value set here.
  webhook = {
    url          = "https://hooks.example.com/permit-elements"
    bearer_token = var.user_management_webhook_token
  }
}

# An audit log component that only admins see.
resource "permitio_elements_config" "audit_log" {
  key           = "audit-log"
  name          = "Audit log"
  elements_type = "audit_log"
  roles_to_levels = {
    LEVEL_1 = [permitio_role.admin.key]
  }
}
