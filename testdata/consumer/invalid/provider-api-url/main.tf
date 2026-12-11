terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

# api_url is an absolute URL with an http or https scheme. Terraform checks a
# provider block only when a resource uses the provider, so the tenant is part of
# the case.
provider "permitio" {
  api_url = "api.permit.io"
}

resource "permitio_tenant" "main" {
  key  = "main"
  name = "Main"
}
