terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

data "permitio_email_template" "user_management" {
  template_type = "user_management"
}

output "user_management_from_address" {
  value = data.permitio_email_template.user_management.from_address
}
