terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

# environment takes a key or an ID; an empty string is not one. Terraform checks a
# provider block only when a resource uses the provider, so the tenant is part of
# the case.
provider "permitio" {
  environment = ""
}

resource "permitio_tenant" "main" {
  key  = "main"
  name = "Main"
}
