variable "policy_repo_private_key" {
  description = "Private SSH key of a deploy key of the policy repository."
  type        = string
  sensitive   = true
}

# A policy repository of a project named by key, through the organization-level
# key, which Permit makes the active one once it finds it valid.
resource "permitio_policy_repo" "billing_policies" {
  provider                = permitio.billing_staging
  project                 = "billing"
  key                     = "policies"
  url                     = "git@git.example.com:acme/billing-policies.git"
  main_branch_name        = "release"
  activate_when_validated = true

  credentials = {
    username    = "git"
    private_key = var.policy_repo_private_key
    public_key  = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIExampleKeyOnly"
  }
}
