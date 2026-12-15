# Import an Elements configuration by its key. The first apply after the import
# updates it in place for what Permit does not return as written: the webhook's
# bearer token, which Permit never returns, and boolean settings, which Permit
# stores as 1 and 0. Leave a webhook that the configuration has in Permit in the
# Terraform configuration: Permit cannot remove a webhook, so the plan replaces a
# configuration whose webhook is left out.
terraform import permitio_elements_config.user_management user-management
