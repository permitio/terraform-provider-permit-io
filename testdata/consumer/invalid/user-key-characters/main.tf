terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

# A user key holds letters, digits, |, @, +, -, . and _, not spaces.
resource "permitio_user" "deploy_bot" {
  key = "deploy bot"
}
