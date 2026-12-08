terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

# api_url is the scheme and host of the API alone: the provider adds the /v2
# paths itself. Terraform checks a provider block only when a resource uses the
# provider, so the tenant is part of the case.
provider "permitio" {
  api_url = "https://api.permit.io/v2"
}

resource "permitio_tenant" "main" {
  key  = "main"
  name = "Main"
}
