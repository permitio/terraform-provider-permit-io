# Import an email configuration by its project and environment, using the format
# project:environment. Each part is a key or an ID. Permit returns the SMTP
# password and the Mailgun API key masked, so the imported state has neither until
# the first apply, which sends the value in the configuration.
terraform import permitio_email_configuration.production_smtp billing:production
