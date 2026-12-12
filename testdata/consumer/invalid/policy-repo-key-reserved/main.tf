terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

# "active" names the route of the project's active repository, not a repository.
resource "permitio_policy_repo" "policies" {
  key = "active"
  url = "git@git.example.com:acme/policies.git"
  credentials = {
    username    = "git"
    private_key = "key"
  }
}
