terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

variable "policy_repo_private_key" {
  description = "Private SSH key of a deploy key of the policy repository."
  type        = string
  sensitive   = true
}

# Managing a policy repository needs a project-level or organization-level API
# key, set here or in the PERMITIO_API_KEY environment variable.
provider "permitio" {}

# Without project, the repository is in the provider's project: the project
# of a project-level key, or the one the provider's project argument names.
resource "permitio_policy_repo" "policies" {
  key                     = "policies"
  url                     = "git@git.example.com:acme/permit-policies.git"
  main_branch_name        = "main"
  activate_when_validated = true

  credentials = {
    username    = "git"
    private_key = var.policy_repo_private_key
  }
}

# Permit checks the repository after it is created. A later refresh shows the
# outcome in status (pending, valid or invalid) and whether it is active.
output "policy_repo_status" {
  value = permitio_policy_repo.policies.status
}
