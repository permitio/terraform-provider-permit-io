terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

# A policy repository key holds letters, digits, - and _, not dots.
resource "permitio_policy_repo" "policies" {
  key = "policies.eu"
  url = "git@git.example.com:acme/policies.git"
  credentials = {
    username    = "git"
    private_key = "key"
  }
}
