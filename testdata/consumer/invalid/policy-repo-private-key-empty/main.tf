terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

# The private key cannot be empty.
resource "permitio_policy_repo" "policies" {
  key = "policies"
  url = "git@git.example.com:acme/policies.git"
  credentials = {
    username    = "git"
    private_key = ""
  }
}
