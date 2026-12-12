terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

# The API takes only an SSH URL for a policy repository, not an HTTPS clone URL.
resource "permitio_policy_repo" "policies" {
  key = "policies"
  url = "https://git.example.com/acme/policies.git"
  credentials = {
    username    = "git"
    private_key = "key"
  }
}
