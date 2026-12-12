# Import an environment of the provider's project by its key, or an environment of
# any project using the format: project:environment. Each part is a key or an ID.
terraform import permitio_environment.staging staging
terraform import permitio_environment.billing_dev billing:dev
