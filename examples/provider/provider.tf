terraform {
  required_providers {
    permitio = {
      source  = "permitio/permit-io"
      version = "~> 1.0"
    }
  }
}

variable "permitio_api_key" {
  description = "A Permit.io API key."
  type        = string
  sensitive   = true
}

# api_key can be left out when the PERMITIO_API_KEY environment variable is set.
# With an organization-level key, set project and environment; with a project-level key,
# set environment to manage objects inside an environment. The PERMITIO_PROJECT and
# PERMITIO_ENVIRONMENT environment variables can set them instead.
provider "permitio" {
  api_key = var.permitio_api_key
}
