terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

# timeout is a number of seconds, at least 1. Terraform checks a provider block
# only when a resource uses the provider, so the tenant is part of the case.
provider "permitio" {
  timeout = 0
}

resource "permitio_tenant" "main" {
  key  = "main"
  name = "Main"
}
