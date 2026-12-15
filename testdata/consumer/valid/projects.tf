# A project, created through the organization-level key without environments, kept
# from being destroyed with every environment in it, and an environment in it.
resource "permitio_project" "ledger" {
  provider      = permitio.billing_staging
  key           = "ledger"
  name          = "Ledger"
  description   = "Accounts and balances"
  urn_namespace = "ledger"

  lifecycle {
    prevent_destroy = true
  }
}

resource "permitio_environment" "ledger_production" {
  provider = permitio.billing_staging
  project  = permitio_project.ledger.key
  key      = "production"
  name     = "Production"
}
