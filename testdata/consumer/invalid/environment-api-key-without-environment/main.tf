terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

# The data source reads the key of the environment it names.
data "permitio_environment_api_key" "staging" {
  project = "billing"
}
