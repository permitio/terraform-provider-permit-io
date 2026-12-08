terraform {
  required_providers {
    permitio = {
      source = "permitio/permit-io"
    }
  }
}

# conditions is one JSON object; a list of conditions goes inside its allOf or
# anyOf.
resource "permitio_user_set" "engineering" {
  key  = "engineering"
  name = "Engineering"
  conditions = jsonencode([
    { "subject.department" = { equals = "engineering" } },
  ])
}
