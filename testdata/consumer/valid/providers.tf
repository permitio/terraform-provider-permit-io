terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

variable "permit_api_key" {
  description = "API key of the Permit.io environment to manage."
  type        = string
  sensitive   = true
}

provider "permitio" {
  api_url = "https://api.permit.io"
  api_key = var.permit_api_key
  timeout = 30
}

variable "permit_organization_api_key" {
  description = "Organization-level API key of the Permit.io workspace."
  type        = string
  sensitive   = true
}

# An organization-level or project-level key works on the environment that project
# and environment name, by key or ID.
provider "permitio" {
  alias       = "billing_staging"
  api_key     = var.permit_organization_api_key
  project     = "billing"
  environment = "staging"
}
