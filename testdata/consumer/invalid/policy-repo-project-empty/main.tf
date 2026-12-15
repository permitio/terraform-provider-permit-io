terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

# project takes the key or ID of a project; an empty string is not one. Leave it
# out for the provider's project.
resource "permitio_policy_repo" "policies" {
  project = ""
  key     = "policies"
  url     = "git@git.example.com:acme/policies.git"
  credentials = {
    username    = "git"
    private_key = "key"
  }
}
